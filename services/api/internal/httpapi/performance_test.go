package httpapi

import (
	"net/http"
	"testing"

	"github.com/ombg/portfolio-tracker/services/api/internal/performance"
)

// Performance API (#33, FR-9, AC-6, AC-7, D-40) on the synthetic ledger of the holdings tests. The return arithmetic
// is tested in internal/returns and internal/daily against golden fixtures; here the scopes, periods and wiring.

func newPerformanceHarness(t *testing.T) *cacheHarness {
	h := newCacheHarness(t)
	h.deps.Performance = h.perf
	h.router = NewRouter(h.deps)
	return h
}

func scopeOf(t *testing.T, rep performance.Report, scope string) performance.ScopeReport {
	t.Helper()
	for _, s := range rep.Scopes {
		if s.Scope == scope {
			return s
		}
	}
	t.Fatalf("no scope %s in %d scopes", scope, len(rep.Scopes))
	return performance.ScopeReport{}
}

func TestPerformanceReport(t *testing.T) {
	h := newPerformanceHarness(t)
	h.seedPortfolio()
	h.close(secS1, "2025-01-10", "20")
	h.close(secS1, "2025-02-10", "30")
	h.close(secS1, "2025-03-31", "32")

	rec := h.do(http.MethodGet, "/api/performance?scope=non_registered", "", h.a)
	wantStatus(t, rec, http.StatusOK, "")
	rep := decodeJSON[performance.Report](t, rec)
	if rep.AsOf != "2025-04-05" || rep.Currency != "CAD" || rep.Chart != "non_registered" {
		t.Fatalf("as_of %s currency %s chart %s", rep.AsOf, rep.Currency, rep.Chart)
	}
	// all, registered, non_registered always, then each account by name.
	var names []string
	for _, s := range rep.Scopes {
		names = append(names, s.Scope)
	}
	if len(names) != 6 || names[0] != "all" || names[1] != "registered" || names[2] != "non_registered" ||
		names[3] != "account:"+nonr.String() || names[4] != "account:"+robo.String() || names[5] != "account:"+tfsa.String() {
		t.Fatalf("scopes %v", names)
	}

	// Non-registered, by hand: deposit 300 (01-02), buy 5 S1 at 30 (02-10, close 30), dividend 1.50 (03-31), close 32
	// (03-31): value 5 x 32 + 151.50 = 311.50. TWR: only 03-31 moves, 311.5 / 300 - 1; money-weighted: -300 then
	// +311.50, the period's own return, the same. The 02-10 close is stale (more than 5 days) from 02-16 to 03-30.
	nr := scopeOf(t, rep, "non_registered")
	dEq(t, "nr total", nr.Value.Total, "311.5")
	dEq(t, "nr net contributions", &nr.Value.NetContributions, "300")
	dEq(t, "nr gain", nr.Value.Gain, "11.5")
	dEq(t, "nr income", &nr.Value.Income, "1.5")
	if nr.Inception == nil || *nr.Inception != "2025-01-02" || nr.Value.Quality.Status != "ok" {
		t.Errorf("nr inception %v quality %+v", nr.Inception, nr.Value.Quality)
	}
	if len(nr.Returns) != 2 || nr.Returns[0].Key != "ytd" || nr.Returns[1].Key != "inception" {
		t.Fatalf("nr periods %+v", nr.Returns)
	}
	for _, p := range nr.Returns {
		if p.TWR.Return == nil || p.MWR.Return == nil {
			t.Fatalf("%s: not available: %+v", p.Key, p)
		}
		if !p.TWR.Return.Round(6).Equal(p.MWR.Return.Round(6)) || p.TWR.Return.Round(6).String() != "0.038333" {
			t.Errorf("%s: twr %s mwr %s", p.Key, p.TWR.Return, p.MWR.Return)
		}
		if p.TWR.Annualised || p.TWR.From != "2025-01-02" || p.TWR.To != "2025-04-05" {
			t.Errorf("%s: %+v", p.Key, p.TWR)
		}
		q := p.TWR.Quality
		if q.Status != "degraded" || len(q.Flags) != 1 || q.Flags[0].Code != "stale_price" || q.Flags[0].Days != 43 {
			t.Errorf("%s quality %+v", p.Key, q)
		}
	}
	// The chart is the requested scope's days, with net contributions so far.
	if len(rep.Series) != 94 || rep.Series[0].Date != "2025-01-02" || rep.Series[93].Date != "2025-04-05" {
		t.Fatalf("series %d points", len(rep.Series))
	}
	dEq(t, "series last value", &rep.Series[93].Value, "311.5")
	dEq(t, "series net contributions", &rep.Series[93].NetContributions, "300")

	// Registered and all add the TFSA (with the GIC at principal) and the managed RRSP (D-14).
	all := scopeOf(t, rep, "all")
	dEq(t, "all net contributions", &all.Value.NetContributions, "1400")
	reg := scopeOf(t, rep, "registered")
	dEq(t, "registered net contributions", &reg.Value.NetContributions, "1100")
	if s := scopeOf(t, rep, "account:"+robo.String()); s.Account == nil || s.Account.Management != "robo" {
		t.Errorf("managed account scope %+v", s.Account)
	}
}

func TestPerformanceScopesAndIsolation(t *testing.T) {
	h := newPerformanceHarness(t)
	h.seedPortfolio()

	wantStatus(t, h.do(http.MethodGet, "/api/performance?scope=bogus", "", h.a), http.StatusBadRequest, "invalid_scope")
	wantStatus(t, h.do(http.MethodGet, "/api/performance?scope=account:"+nonr.String()+"0", "", h.a),
		http.StatusBadRequest, "invalid_scope")
	missing := "account:21000000-0000-0000-0000-0000000000ff"
	wantStatus(t, h.do(http.MethodGet, "/api/performance?scope="+missing, "", h.a), http.StatusNotFound, "not_found")

	// Another user's account looks like a missing one, and their report has none of user A's scopes (FR-1).
	b := h.secondUser()
	wantStatus(t, h.do(http.MethodGet, "/api/performance?scope=account:"+tfsa.String(), "", b), http.StatusNotFound,
		"not_found")
	rec := h.do(http.MethodGet, "/api/performance", "", b)
	wantStatus(t, rec, http.StatusOK, "")
	rep := decodeJSON[performance.Report](t, rec)
	if len(rep.Scopes) != 3 || len(rep.Series) != 0 {
		t.Fatalf("user B: %d scopes, %d points", len(rep.Scopes), len(rep.Series))
	}
	for _, s := range rep.Scopes {
		if s.Value.Total != nil || len(s.Returns) != 0 || s.Inception != nil {
			t.Errorf("user B %s: %+v", s.Scope, s)
		}
	}
	if rec := h.do(http.MethodGet, "/api/performance", "", nil); rec.Code != http.StatusUnauthorized {
		t.Errorf("signed out: %d", rec.Code)
	}
}

// Per-security returns (#88): per account (the managed one too) and combined without the managed account (D-14).
func TestSecurityPerformance(t *testing.T) {
	h := newPerformanceHarness(t)
	h.seedPortfolio()
	h.close(secS1, "2025-01-10", "20")
	h.close(secS1, "2025-02-10", "30")
	h.close(secS1, "2025-03-31", "32")

	rec := h.do(http.MethodGet, "/api/securities/"+secS1.String()+"/performance", "", h.a)
	wantStatus(t, rec, http.StatusOK, "")
	rep := decodeJSON[performance.SecurityReport](t, rec)
	if rep.AsOf != "2025-04-05" || len(rep.Accounts) != 3 || rep.Combined == nil {
		t.Fatalf("as_of %s accounts %d combined %v", rep.AsOf, len(rep.Accounts), rep.Combined)
	}
	// Non-registered, by hand: 5 bought at 30 (the day's close, no commission), worth 5 x 32 on 03-31 plus the
	// dividend of 1.50 that day: (160 + 1.5) / 150 - 1 = 0.076667.
	var nr *performance.AccountReturns
	for i := range rep.Accounts {
		if rep.Accounts[i].Account.ID == nonr {
			nr = &rep.Accounts[i]
		}
	}
	if nr == nil || len(nr.Returns) != 2 || nr.Returns[1].Key != "inception" {
		t.Fatalf("non-registered %+v", nr)
	}
	if r := nr.Returns[1].TWR.Return; r == nil || r.Round(6).String() != "0.076667" {
		t.Errorf("non-registered TWR %v", r)
	}
	if len(rep.Combined.Excluded) != 1 || rep.Combined.Excluded[0].AccountID != robo {
		t.Errorf("combined excluded %+v", rep.Combined.Excluded)
	}

	wantStatus(t, h.do(http.MethodGet, "/api/securities/"+secB.String()+"/performance", "", h.a), http.StatusNotFound,
		"not_found")
	wantStatus(t, h.do(http.MethodGet, "/api/securities/nope/performance", "", h.a), http.StatusNotFound, "not_found")
	b := h.secondUser()
	wantStatus(t, h.do(http.MethodGet, "/api/securities/"+secS1.String()+"/performance", "", b), http.StatusNotFound,
		"not_found")
}
