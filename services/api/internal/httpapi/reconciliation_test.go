package httpapi

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/ombg/portfolio-tracker/services/api/internal/reconcile"
)

// Snapshot commit and reconciliation (#44, FR-4, AC-5, D-11, D-44). Synthetic accounts and securities (D-20).
//
// seedPortfolio's TFSA on 2025-02-01: QZGR 10, the GIC 500 units, CAD cash 1,000 - 200 - 500 = 300.

func snapLine(acct uuid.UUID, asOf, line string, sec map[string]any, qty, cash, cur string) json.RawMessage {
	n := map[string]any{"account_id": acct, "as_of": asOf, "line": line, "security": sec, "currency": cur,
		"quantity": nil, "cash": nil, "broker_price": nil, "broker_book_value": nil, "broker_market_value": nil,
		"value_currency": nil, "asset_class_hint": nil}
	if qty != "" {
		n["quantity"], n["broker_market_value"], n["value_currency"] = qty, "100", cur
	}
	if cash != "" {
		n["cash"] = cash
	}
	b, _ := json.Marshal(n)
	return b
}

func (h *holdingsHarness) stageSnapshot(rows []stagedRow) uuid.UUID {
	h.t.Helper()
	id := h.stage(rows)
	h.exec("UPDATE imports.import_batches SET kind = 'snapshot' WHERE id = $1", id)
	return id
}

func (h *holdingsHarness) reconciliation(id uuid.UUID, cookie *http.Cookie) reconcile.Detail {
	h.t.Helper()
	rec := h.do(http.MethodGet, "/api/reconciliation/snapshots/"+id.String(), "", cookie)
	wantStatus(h.t, rec, http.StatusOK, "")
	return decodeJSON[reconcile.Detail](h.t, rec)
}

func (h *holdingsHarness) snapshots(cookie *http.Cookie) []reconcile.Summary {
	h.t.Helper()
	rec := h.do(http.MethodGet, "/api/reconciliation", "", cookie)
	wantStatus(h.t, rec, http.StatusOK, "")
	return decodeJSON[struct {
		Snapshots []reconcile.Summary `json:"snapshots"`
	}](h.t, rec).Snapshots
}

func lineBy(t *testing.T, d reconcile.Detail, key string) reconcile.LineOut {
	t.Helper()
	for _, l := range d.Lines {
		k := ""
		if l.Security != nil {
			if l.Security.Symbol != nil {
				k = *l.Security.Symbol
			}
		} else {
			k = "cash:" + *l.Currency
		}
		if k == key {
			return l
		}
	}
	t.Fatalf("no line %s in %+v", key, d.Lines)
	return reconcile.LineOut{}
}

func TestSnapshotReconciliation(t *testing.T) {
	h := newHoldingsHarness(t)
	h.seedPortfolio()

	batch := h.stageSnapshot([]stagedRow{
		row(1, "ok", snapLine(tfsa, "2025-02-01", "cash", nil, "", "300", "CAD")),
		row(2, "ok", snapLine(tfsa, "2025-02-01", "cash", nil, "", "0", "USD")),
		row(3, "ok", snapLine(tfsa, "2025-02-01", "position", listed("QZGR", "TSX"), "12", "", "CAD")),
		row(4, "warning", snapLine(tfsa, "2025-02-01", "position", listed("QZNW", "TSX"), "4", "", "CAD")),
	})
	res := h.commit(batch)
	if res.Result.Snapshots != 1 || res.Result.Lines != 4 || res.Result.Inserted != 0 {
		t.Fatalf("commit %+v", res.Result)
	}
	if res.Import.Kind != "snapshot" || res.Import.Status != "committed" {
		t.Errorf("import %+v", res.Import)
	}
	if n := h.scalar("SELECT count(*) FROM core.transactions WHERE import_batch_id = $1", batch); n != int64(0) {
		t.Errorf("a snapshot wrote %v ledger rows", n)
	}

	list := h.snapshots(h.a)
	if len(list) != 1 || list[0].Status != "differences" || list[0].AsOf != "2025-02-01" || list[0].Source != "import" ||
		list[0].Counts != (reconcile.Counts{Matched: 2, Unresolved: 3}) || list[0].ImportID == nil || *list[0].ImportID != batch {
		t.Fatalf("list %+v", list)
	}
	snap := list[0].ID
	d := h.reconciliation(snap, h.a)
	for key, want := range map[string][2]string{
		"QZGR":     {reconcile.QuantityDifference, "-2"},
		"QZNW":     {reconcile.MissingInLedger, "-4"},
		"cash:CAD": {reconcile.Matched, "0"},
		"cash:USD": {reconcile.Matched, "0"},
	} {
		if l := lineBy(t, d, key); l.Status != want[0] || !decEq(l.Delta, want[1]) {
			t.Errorf("%s: %s %s, want %v", key, l.Status, l.Delta, want)
		}
	}
	var gic *reconcile.LineOut
	for i := range d.Lines {
		if d.Lines[i].Security != nil && d.Lines[i].Security.ID == secG {
			gic = &d.Lines[i]
		}
	}
	if gic == nil || gic.Status != reconcile.MissingInSnapshot || gic.Snapshot != nil || !decEq(gic.Ledger, "500") {
		t.Errorf("GIC line %+v", gic)
	}
	if d.Tolerances["quantity"] != "0.0001" || d.Tolerances["cash"] != "0.01" {
		t.Errorf("tolerances %v", d.Tolerances)
	}

	// Accept QZGR with a note; it holds for delta -2 only.
	qzgr := lineBy(t, d, "QZGR").Security.ID
	body := `{"security_id": "` + qzgr.String() + `", "note": "two shares in transit"}`
	rec := h.do(http.MethodPost, "/api/reconciliation/snapshots/"+snap.String()+"/accept", body, h.a)
	wantStatus(t, rec, http.StatusCreated, "")
	acc := decodeJSON[reconcile.AcceptanceOut](t, rec)
	d = h.reconciliation(snap, h.a)
	if l := lineBy(t, d, "QZGR"); !l.Accepted || l.Acceptance == nil || l.Acceptance.Note != "two shares in transit" {
		t.Errorf("accepted line %+v", l)
	}
	if d.Counts != (reconcile.Counts{Matched: 2, Accepted: 1, Unresolved: 2}) || d.Status != "differences" {
		t.Errorf("counts %+v %s", d.Counts, d.Status)
	}

	// The ledger changes (a missing buy is added): the delta is -1 now, so the acceptance no longer holds (NFR-4).
	h.tx(h.userA, tfsa, "BUY", "2025-01-20", &secS1, "1", "20", "-20")
	d = h.reconciliation(snap, h.a)
	if l := lineBy(t, d, "QZGR"); l.Accepted || !l.StaleAcceptance || !decEq(l.Delta, "-1") {
		t.Errorf("stale acceptance %+v", l)
	}
	if l := lineBy(t, d, "cash:CAD"); l.Status != reconcile.CashDifference || !decEq(l.Delta, "-20") {
		t.Errorf("cash after the buy %+v", l)
	}

	// Refusals.
	for _, c := range []struct{ body, field string }{
		{`{"security_id": "` + qzgr.String() + `", "note": " "}`, "note"},
		{`{"note": "x"}`, "security_id"},
		{`{"currency": "USD", "note": "x"}`, "security_id"}, // matches: nothing to accept
		{`{"security_id": "` + uuid.NewString() + `", "note": "x"}`, "security_id"},
	} {
		rec := h.do(http.MethodPost, "/api/reconciliation/snapshots/"+snap.String()+"/accept", c.body, h.a)
		wantStatus(t, rec, http.StatusUnprocessableEntity, "")
		if got := decodeJSON[map[string]string](t, rec); got["error"] != "validation_failed" || got["field"] != c.field {
			t.Errorf("%s: %v", c.body, got)
		}
	}

	// A newer snapshot of the same account and day supersedes the first; the first stays listed.
	b2 := h.stageSnapshot([]stagedRow{row(1, "ok", snapLine(tfsa, "2025-02-01", "cash", nil, "", "280", "CAD"))})
	h.commit(b2)
	list = h.snapshots(h.a)
	if len(list) != 2 || list[0].SupersededAt != nil || list[1].SupersededAt == nil {
		t.Fatalf("after a second snapshot %+v", list)
	}
	rec = h.do(http.MethodPost, "/api/reconciliation/snapshots/"+snap.String()+"/accept",
		`{"currency": "CAD", "note": "x"}`, h.a)
	wantStatus(t, rec, http.StatusUnprocessableEntity, "validation_failed")

	// Another user sees none of it.
	b := h.secondUser()
	if l := h.snapshots(b); len(l) != 0 {
		t.Errorf("leaks to user B: %+v", l)
	}
	wantStatus(t, h.do(http.MethodGet, "/api/reconciliation/snapshots/"+snap.String(), "", b), http.StatusNotFound, "not_found")
	wantStatus(t, h.do(http.MethodDelete, "/api/reconciliation/acceptances/"+acc.ID.String(), "", b), http.StatusNotFound, "not_found")

	// Removing the acceptance supersedes it (kept in the history).
	wantStatus(t, h.do(http.MethodDelete, "/api/reconciliation/acceptances/"+acc.ID.String(), "", h.a), http.StatusNoContent, "")
	wantStatus(t, h.do(http.MethodDelete, "/api/reconciliation/acceptances/"+acc.ID.String(), "", h.a), http.StatusNotFound, "not_found")
	d = h.reconciliation(snap, h.a)
	if len(d.Acceptances) != 1 || d.Acceptances[0].SupersededAt == nil || lineBy(t, d, "QZGR").Acceptance != nil {
		t.Errorf("after removal %+v", d.Acceptances)
	}
	wantStatus(t, h.do(http.MethodGet, "/api/reconciliation", "", nil), http.StatusUnauthorized, "")
}

// Manual snapshots, opening positions and the history checks (#43, D-24, D-31, D-44).
func TestManualSnapshotOpeningAndQuality(t *testing.T) {
	h := newHoldingsHarness(t)
	h.seedPortfolio() // TFSA's first transaction 2025-01-02

	// The TFSA opened 2024-10-01: its export starts 93 days later. A sale without a buy in the margin account.
	h.exec("UPDATE core.accounts SET opened_on = '2024-10-01' WHERE id = $1", tfsa)
	secN := uuid.MustParse("31000000-0000-0000-0000-000000000043") // only this test uses it (the master is global)
	h.security(secN, "SYNTHETIC NEGATIVE CO", "QZNG", "")
	h.tx(h.userA, nonr, "SELL", "2025-03-01", &secN, "-4", "10", "40")
	type issues struct {
		Issues []struct {
			Kind             string `json:"kind"`
			Account          struct{ Name string }
			Security         *struct{ Symbol *string }
			FirstTransaction *string `json:"first_transaction"`
			Days             int     `json:"days"`
			Since            *string `json:"since"`
			Quantity         *string `json:"quantity"`
		} `json:"issues"`
	}
	q := decodeJSON[issues](t, h.do(http.MethodGet, "/api/quality", "", h.a))
	if len(q.Issues) != 2 {
		t.Fatalf("issues %+v", q.Issues)
	}
	byKind := map[string]int{}
	for i, is := range q.Issues {
		byKind[is.Kind] = i
	}
	gap, neg := q.Issues[byKind["history_gap_start"]], q.Issues[byKind["negative_holding"]]
	if gap.Account.Name != "Synthetic TFSA" || gap.Days != 93 || *gap.FirstTransaction != "2025-01-02" {
		t.Errorf("gap %+v", gap)
	}
	if neg.Account.Name != "Synthetic Cash" || *neg.Security.Symbol != "QZNG" || *neg.Since != "2025-03-01" || !decEq(*neg.Quantity, "-4") {
		t.Errorf("negative %+v", neg)
	}

	// Opening positions for the TFSA on its opening day: the gap closes. Re-importing replaces the first file.
	open := func(rows []stagedRow) uuid.UUID {
		id := h.stage(rows)
		h.exec("UPDATE imports.import_batches SET kind = 'opening' WHERE id = $1", id)
		return id
	}
	pos := norm(map[string]any{"account_id": tfsa, "type": "TRANSFER_IN", "trade_date": "2024-10-01",
		"security": listed("QZGR", "TSX"), "quantity": "5", "price": "18", "gross_amount": "90", "net_amount": "0",
		"currency": "CAD", "natural_key": strings.Repeat("a", 64)})
	cash := norm(map[string]any{"account_id": tfsa, "type": "TRANSFER_IN", "trade_date": "2024-10-01",
		"net_amount": "50", "currency": "CAD", "natural_key": strings.Repeat("b", 64)})
	first := open([]stagedRow{row(1, "ok", pos), row(2, "ok", cash)})
	if r := h.commit(first); r.Result.Inserted != 2 || r.Result.Replaced != 0 {
		t.Fatalf("first opening commit %+v", r.Result)
	}
	if n := h.scalar("SELECT count(*) FROM core.transactions WHERE import_batch_id = $1 AND origin = 'opening_balance'", first); n != int64(2) {
		t.Errorf("%v opening rows", n)
	}
	q = decodeJSON[issues](t, h.do(http.MethodGet, "/api/quality", "", h.a))
	if len(q.Issues) != 1 || q.Issues[0].Kind != "negative_holding" {
		t.Errorf("after opening positions %+v", q.Issues)
	}
	second := open([]stagedRow{row(1, "ok", cash)}) // the same cash, without the position
	if r := h.commit(second); r.Result.Inserted != 1 || r.Result.Replaced != 2 {
		t.Fatalf("second opening commit %+v", r.Result)
	}
	if n := h.scalar(`SELECT count(*) FROM core.v_ledger WHERE origin = 'opening_balance'`); n != int64(1) {
		t.Errorf("%v opening rows in the ledger after the replacement, want 1", n)
	}
	if n := h.scalar(`SELECT count(*) FROM core.transactions WHERE origin = 'opening_balance'`); n != int64(3) {
		t.Errorf("%v stored opening rows, want 3 (voided rows stay, D-7)", n)
	}

	// A manual snapshot of the TFSA (QZGR 10 and 300 CAD as on 2025-02-01; the opening cash adds 50 to the ledger).
	body := `{"account_id": "` + tfsa.String() + `", "as_of": "2025-02-01", "note": "statement of February",
		"lines": [{"security_id": "` + secS1.String() + `", "quantity": "10"}, {"currency": "cad", "cash": "300"}]}`
	rec := h.do(http.MethodPost, "/api/snapshots", body, h.a)
	wantStatus(t, rec, http.StatusCreated, "")
	d := decodeJSON[reconcile.Detail](t, rec)
	if d.Source != "manual" || d.Note == nil || *d.Note != "statement of February" || len(d.Lines) != 3 {
		t.Fatalf("manual snapshot %+v", d)
	}
	if l := lineBy(t, d, "QZGR"); l.Status != reconcile.Matched {
		t.Errorf("QZGR %+v", l)
	}
	if l := lineBy(t, d, "cash:CAD"); l.Status != reconcile.CashDifference || !decEq(l.Delta, "50") {
		t.Errorf("cash %+v", l)
	}

	b := h.secondUser()
	for _, c := range []struct {
		body, field string
		who         *http.Cookie
	}{
		{`{"account_id": "` + tfsa.String() + `", "as_of": "2025-02-01", "lines": []}`, "lines", h.a},
		{`{"account_id": "` + tfsa.String() + `", "as_of": "2099-01-01", "lines": [{"currency": "CAD", "cash": "1"}]}`, "as_of", h.a},
		{`{"account_id": "` + tfsa.String() + `", "as_of": "2025-02-01", "lines": [{"currency": "XXX", "cash": "1"}]}`, "lines[0]", h.a},
		{`{"account_id": "` + tfsa.String() + `", "as_of": "2025-02-01", "lines": [{"security_id": "` + secB.String() + `", "quantity": "1"}]}`, "lines[0]", h.a},
		{`{"account_id": "` + tfsa.String() + `", "as_of": "2025-02-01", "lines": [{"currency": "CAD", "cash": "1"}, {"currency": "CAD", "cash": "2"}]}`, "lines[1]", h.a},
		{`{"account_id": "` + tfsa.String() + `", "as_of": "2025-02-01", "lines": [{"currency": "CAD", "cash": "1"}]}`, "account_id", b},
	} {
		rec := h.do(http.MethodPost, "/api/snapshots", c.body, c.who)
		wantStatus(t, rec, http.StatusUnprocessableEntity, "")
		if got := decodeJSON[map[string]string](t, rec); got["field"] != c.field {
			t.Errorf("%s: %v, want %s", c.body, got, c.field)
		}
	}
	if q := decodeJSON[issues](t, h.do(http.MethodGet, "/api/quality", "", b)); len(q.Issues) != 0 {
		t.Errorf("leaks to user B: %+v", q.Issues)
	}
}
