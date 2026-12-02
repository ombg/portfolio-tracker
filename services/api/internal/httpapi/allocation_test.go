package httpapi

import (
	"net/http"
	"testing"

	"github.com/google/uuid"

	"github.com/ombg/portfolio-tracker/services/api/internal/allocation"
	"github.com/ombg/portfolio-tracker/services/api/internal/holdings"
	"github.com/ombg/portfolio-tracker/services/api/internal/overrides"
)

// Allocation API (#40, FR-11, AC-10, AC-11, D-42) on the synthetic ledger of the holdings tests. The arithmetic is
// tested in internal/allocation against a golden fixture; here the scopes, the classification it reads, and
// isolation. S1 closes at 32: TFSA 10 x 32 = 320, GIC 500 at principal, cash 300; Cash 5 x 32 = 160, cash 151.50;
// the managed RRSP is one line, 3 x 32 + cash 25 = 121. Total 1,552.50.

func bucket(t *testing.T, rep holdings.AllocationReport, dim, key string) allocation.Bucket {
	t.Helper()
	for _, d := range rep.Dimensions {
		if d.Key != dim {
			continue
		}
		for _, b := range d.Buckets {
			if b.Key == key {
				return b
			}
		}
		t.Fatalf("%s has no bucket %s: %+v", dim, key, d.Buckets)
	}
	t.Fatalf("no dimension %s", dim)
	return allocation.Bucket{}
}

func keys(rep holdings.AllocationReport, dim string) []string {
	var out []string
	for _, d := range rep.Dimensions {
		if d.Key == dim {
			for _, b := range d.Buckets {
				out = append(out, b.Key)
			}
		}
	}
	return out
}

func TestAllocationReport(t *testing.T) {
	h := newIncomeHarness(t)
	h.deps.Overrides = &overrides.Store{Pool: h.store.Pool, Now: fixedNow("2025-04-05T15:00:00Z")}
	h.router = NewRouter(h.deps)
	h.seedPortfolio()
	h.exec(`INSERT INTO market.prices (security_id, kind, trade_date, observed_at, price, currency, source)
		VALUES ($1, 'close', '2025-03-31', '2025-03-31 20:00Z', 32, 'CAD', 'yahoo')`, secS1)

	get := func(scope string) holdings.AllocationReport {
		t.Helper()
		rec := h.do(http.MethodGet, "/api/allocation?scope="+scope, "", h.a)
		wantStatus(t, rec, http.StatusOK, "")
		return decodeJSON[holdings.AllocationReport](t, rec)
	}
	rep := get("all")
	if rep.Scope != "all" || rep.AsOf != "2025-04-05" || rep.Currency != "CAD" || len(rep.Accounts) != 3 ||
		len(rep.Securities) != 2 {
		t.Fatalf("scope %s as_of %s accounts %d securities %d", rep.Scope, rep.AsOf, len(rep.Accounts), len(rep.Securities))
	}
	dEq(t, "total", rep.Total, "1552.50")
	// S1 is not classified yet: its sector is Unclassified (flagged), never dropped; the GIC defaults to Fixed income.
	if got := keys(rep, allocation.Sector); len(got) != 4 || got[0] != "Fixed income" || got[1] != "Cash" ||
		got[2] != "Multi-sector fund" || got[3] != allocation.Unclassified {
		t.Errorf("sector buckets %v", got)
	}
	u := bucket(t, rep, allocation.Sector, allocation.Unclassified)
	dEq(t, "unclassified", &u.Value, "480")
	if !u.Unclassified || u.Lines != 2 {
		t.Errorf("unclassified bucket %+v", u)
	}
	c := bucket(t, rep, allocation.Sector, "Cash")
	dEq(t, "cash", &c.Value, "451.50")
	m := bucket(t, rep, allocation.Security, "account:"+robo.String())
	dEq(t, "managed line", &m.Value, "121")
	if m.Label != "Synthetic Managed RRSP portfolio" {
		t.Errorf("managed label %q", m.Label)
	}
	gic := bucket(t, rep, allocation.Security, secG.String())
	dEq(t, "GIC share", &gic.Share, "0.322061") // 500 / 1552.50
	if rep.Concentration.Largest == nil || rep.Concentration.Largest.Key != secG.String() || rep.Concentration.Count != 3 {
		t.Errorf("concentration %+v", rep.Concentration)
	}
	r := bucket(t, rep, allocation.Region, "Canada")
	dEq(t, "Canada before the override", &r.Value, "1431.50") // S1 480 + GIC 500 + CAD cash 451.50

	// A classification override moves the security's value at once (AC-13).
	wantStatus(t, h.do(http.MethodPost, "/api/overrides/classification", `{"security_id": "`+secS1.String()+
		`", "field": "region", "value": "Global", "reason": "holds world equities"}`, h.a), http.StatusCreated, "")
	rep = get("all")
	g := bucket(t, rep, allocation.Region, "Global")
	dEq(t, "Global after the override", &g.Value, "480")
	r = bucket(t, rep, allocation.Region, "Canada")
	dEq(t, "Canada after the override", &r.Value, "951.50")

	dEq(t, "registered", get("registered").Total, "1241")                // TFSA 1,120 + managed 121
	dEq(t, "one account", get("account:"+nonr.String()).Total, "311.50") // 160 + 151.50
	wantStatus(t, h.do(http.MethodGet, "/api/allocation?scope=account:"+uuid.NewString(), "", h.a), http.StatusNotFound, "not_found")
	wantStatus(t, h.do(http.MethodGet, "/api/allocation?scope=nope", "", h.a), http.StatusBadRequest, "invalid_scope")
	wantStatus(t, h.do(http.MethodGet, "/api/allocation", "", nil), http.StatusUnauthorized, "")

	// Another user sees nothing of this (FR-1).
	b := h.secondUser()
	rec := h.do(http.MethodGet, "/api/allocation", "", b)
	wantStatus(t, rec, http.StatusOK, "")
	other := decodeJSON[holdings.AllocationReport](t, rec)
	if other.Total != nil || len(other.Accounts) != 0 || len(other.Excluded) != 0 || len(keys(other, allocation.Sector)) != 0 {
		t.Errorf("user B sees %+v", other)
	}
	wantStatus(t, h.do(http.MethodGet, "/api/allocation?scope=account:"+tfsa.String(), "", b), http.StatusNotFound, "not_found")
}
