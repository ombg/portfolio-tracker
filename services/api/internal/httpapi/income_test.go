package httpapi

import (
	"net/http"
	"testing"

	"github.com/ombg/portfolio-tracker/services/api/internal/holdings"
	"github.com/ombg/portfolio-tracker/services/api/internal/income"
)

// Income API (#36, FR-10, AC-9, D-41) on the synthetic ledger of the holdings tests. The arithmetic is tested in
// internal/income against a golden fixture; here the scopes, the holdings and events it reads, and isolation.

func newIncomeHarness(t *testing.T) *holdingsHarness {
	h := newHoldingsHarness(t)
	h.deps.Holdings = &holdings.Store{Pool: h.store.Pool, Now: fixedNow("2025-04-05T15:00:00Z")}
	h.router = NewRouter(h.deps)
	return h
}

func TestIncomeReport(t *testing.T) {
	h := newIncomeHarness(t)
	h.seedPortfolio()
	h.exec(`INSERT INTO market.prices (security_id, kind, trade_date, observed_at, price, currency, source)
		VALUES ($1, 'close', '2025-03-31', '2025-03-31 20:00Z', 32, 'CAD', 'yahoo')`, secS1)
	for _, ex := range []string{"2024-06-20", "2024-09-20", "2024-12-20", "2025-03-20"} {
		h.exec(`INSERT INTO market.dividend_events (security_id, ex_date, amount, currency, source)
			VALUES ($1, $2::date, 0.10, 'CAD', 'yahoo')`, secS1, ex)
	}

	rec := h.do(http.MethodGet, "/api/income", "", h.a)
	wantStatus(t, rec, http.StatusOK, "")
	rep := decodeJSON[holdings.IncomeReport](t, rec)
	if rep.Scope != "all" || rep.AsOf != "2025-04-05" || rep.Currency != "CAD" || len(rep.Accounts) != 3 {
		t.Fatalf("scope %s as_of %s currency %s accounts %d", rep.Scope, rep.AsOf, rep.Currency, len(rep.Accounts))
	}
	// One payment: the non-registered account's dividend of 1.50 on 2025-03-31.
	if len(rep.Payments) != 1 || rep.Payments[0].Kind != income.KindDividend || rep.Payments[0].Date != "2025-03-31" {
		t.Fatalf("payments %+v", rep.Payments)
	}
	dEq(t, "total net", rep.Total.Net, "1.5")
	dEq(t, "trailing gross", rep.Trailing.Gross, "1.5")
	if len(rep.ByMonth) != 1 || rep.ByMonth[0].Key != "2025-03" || len(rep.BySecurity) != 1 {
		t.Errorf("by month %+v by security %+v", rep.ByMonth, rep.BySecurity)
	}

	// Estimates: quarterly 0.10 on the TFSA's 10 and the non-registered 5 shares; the managed account has none
	// (D-14), the GIC without terms none either. Pay dates 11 days after the ex-date (03-20 -> 03-31).
	got := map[string]income.Estimate{}
	for _, e := range rep.Estimates {
		got[e.AccountID+"/"+e.SecurityID] = e
	}
	if len(rep.Estimates) != 3 {
		t.Fatalf("estimates %+v", rep.Estimates)
	}
	tf := got[tfsa.String()+"/"+secS1.String()]
	dEq(t, "TFSA forward", tf.ForwardIncomeCAD, "4")
	dEq(t, "TFSA forward yield", tf.ForwardYield, "0.0125") // 4 / (10 x 32)
	dEq(t, "TFSA yield on cost", tf.YieldOnCost, "0.02")    // 4 / 200
	if g := got[tfsa.String()+"/"+secG.String()]; g.Reason != income.NoDividendData {
		t.Errorf("GIC estimate %+v", g)
	}
	dEq(t, "forward income", rep.Forward.Income, "6")
	if rep.Forward.Excluded != 1 {
		t.Errorf("forward excluded %d", rep.Forward.Excluded)
	}
	if len(rep.Schedule) != 8 || rep.Schedule[0].ExDate != "2025-06-20" || rep.Schedule[0].PayDate == nil ||
		*rep.Schedule[0].PayDate != "2025-07-01" {
		t.Errorf("schedule %+v", rep.Schedule)
	}
	if len(rep.Securities) != 2 {
		t.Errorf("securities %+v", rep.Securities)
	}

	// Registered: the TFSA and the managed RRSP; no payments.
	rec = h.do(http.MethodGet, "/api/income?scope=registered", "", h.a)
	wantStatus(t, rec, http.StatusOK, "")
	reg := decodeJSON[holdings.IncomeReport](t, rec)
	if len(reg.Payments) != 0 || reg.Total.Net != nil || len(reg.Accounts) != 2 || len(reg.Estimates) != 2 {
		t.Errorf("registered: %d payments, total %v, %d accounts, %d estimates", len(reg.Payments), reg.Total.Net,
			len(reg.Accounts), len(reg.Estimates))
	}
}

func TestIncomeScopesAndIsolation(t *testing.T) {
	h := newIncomeHarness(t)
	h.seedPortfolio()
	wantStatus(t, h.do(http.MethodGet, "/api/income?scope=bogus", "", h.a), http.StatusBadRequest, "invalid_scope")
	missing := "account:21000000-0000-0000-0000-0000000000ff"
	wantStatus(t, h.do(http.MethodGet, "/api/income?scope="+missing, "", h.a), http.StatusNotFound, "not_found")

	// Another user's account looks missing, and their report is empty (FR-1).
	b := h.secondUser()
	wantStatus(t, h.do(http.MethodGet, "/api/income?scope=account:"+nonr.String(), "", b), http.StatusNotFound,
		"not_found")
	rec := h.do(http.MethodGet, "/api/income", "", b)
	wantStatus(t, rec, http.StatusOK, "")
	rep := decodeJSON[holdings.IncomeReport](t, rec)
	if len(rep.Payments) != 0 || len(rep.Estimates) != 0 || len(rep.Accounts) != 0 || len(rep.Securities) != 0 {
		t.Errorf("user B: %+v", rep)
	}
	if rec := h.do(http.MethodGet, "/api/income", "", nil); rec.Code != http.StatusUnauthorized {
		t.Errorf("signed out: %d", rec.Code)
	}
}
