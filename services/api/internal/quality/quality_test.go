package quality

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/shopspring/decimal"

	"github.com/ombg/portfolio-tracker/services/api/internal/calc"
)

// Golden cases testdata/synthetic/history_gap (D-24), worked by hand.

type jsonTx struct {
	ID, Account, Type, Date, Security, Currency string
	Quantity, Price, GrossAmount                *string
	NetAmount                                   string `json:"net_amount"`
}

func (j *jsonTx) UnmarshalJSON(b []byte) error {
	var m map[string]*string
	if err := json.Unmarshal(b, &m); err != nil {
		return err
	}
	get := func(k string) string {
		if v := m[k]; v != nil {
			return *v
		}
		return ""
	}
	*j = jsonTx{ID: get("id"), Account: get("account"), Type: get("type"), Date: get("date"), Security: get("security"),
		Currency: get("currency"), Quantity: m["quantity"], Price: m["price"], GrossAmount: m["gross_amount"],
		NetAmount: get("net_amount")}
	return nil
}

type golden struct {
	Accounts []struct {
		ID       string  `json:"id"`
		OpenedOn *string `json:"opened_on"`
	}
	Ledger, Opening []jsonTx
	RawBefore       []map[string]any `json:"expected_before"`
	RawAfter        []map[string]any `json:"expected_after"`
}

func day(t *testing.T, s string) time.Time {
	t.Helper()
	d, err := time.Parse(time.DateOnly, s)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func txs(t *testing.T, in []jsonTx) []calc.Tx {
	var out []calc.Tx
	dp := func(s *string) *decimal.Decimal {
		if s == nil {
			return nil
		}
		d := decimal.RequireFromString(*s)
		return &d
	}
	for _, j := range in {
		out = append(out, calc.Tx{ID: j.ID, AccountID: j.Account, Type: j.Type, TradeDate: day(t, j.Date),
			SecurityID: j.Security, Quantity: dp(j.Quantity), Price: dp(j.Price), GrossAmount: dp(j.GrossAmount),
			NetAmount: decimal.RequireFromString(j.NetAmount), Currency: j.Currency})
	}
	return out
}

func asMaps(issues []Issue) []map[string]any {
	out := []map[string]any{}
	for _, i := range issues {
		m := map[string]any{"kind": i.Kind, "account": i.AccountID}
		if i.Kind == HistoryGapStart {
			m["opened_on"], m["first_transaction"] = i.OpenedOn.Format(time.DateOnly), i.FirstTransaction.Format(time.DateOnly)
			m["days"] = float64(i.Days)
		} else {
			m["security"], m["since"], m["quantity"] = i.Security, i.Since.Format(time.DateOnly), i.Quantity
		}
		out = append(out, m)
	}
	return out
}

func TestGoldenHistoryGap(t *testing.T) {
	_, f, _, _ := runtime.Caller(0)
	b, err := os.ReadFile(filepath.Join(filepath.Dir(f), "..", "..", "..", "..", "testdata", "synthetic", "history_gap", "cases.json"))
	if err != nil {
		t.Fatal(err)
	}
	var g golden
	if err := json.Unmarshal(b, &g); err != nil {
		t.Fatal(err)
	}
	var accounts []Account
	for _, a := range g.Accounts {
		acc := Account{ID: a.ID}
		if a.OpenedOn != nil {
			d := day(t, *a.OpenedOn)
			acc.OpenedOn = &d
		}
		accounts = append(accounts, acc)
	}
	check := func(name string, ledger []calc.Tx, want []map[string]any) {
		t.Helper()
		got, _ := json.Marshal(asMaps(Check(accounts, ledger)))
		w, _ := json.Marshal(want)
		if string(got) != string(w) {
			t.Errorf("%s:\n got %s\nwant %s", name, got, w)
		}
	}
	check("before", txs(t, g.Ledger), g.RawBefore)
	// Opening rows come first in replay order (their day is the earliest).
	check("after opening positions", append(txs(t, g.Opening), txs(t, g.Ledger)...), g.RawAfter)
}
