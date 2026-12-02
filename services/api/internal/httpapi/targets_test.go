package httpapi

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/ombg/portfolio-tracker/services/api/internal/allocation"
	"github.com/ombg/portfolio-tracker/services/api/internal/holdings"
)

// Allocation targets (#39, FR-11, D-42): per user, replaced per dimension, applied to every scope; targets that do not
// sum to 100% are flagged, never rescaled. The arithmetic is in the allocation golden fixture.

func TestAllocationTargets(t *testing.T) {
	h := newIncomeHarness(t)
	h.seedPortfolio()
	h.exec(`INSERT INTO market.prices (security_id, kind, trade_date, observed_at, price, currency, source)
		VALUES ($1, 'close', '2025-03-31', '2025-03-31 20:00Z', 32, 'CAD', 'yahoo')`, secS1)

	type list struct {
		Targets holdings.Targets `json:"targets"`
	}
	got := decodeJSON[list](t, h.do(http.MethodGet, "/api/targets", "", h.a))
	if len(got.Targets) != 4 || len(got.Targets["sector"]) != 0 {
		t.Fatalf("initial targets %+v", got.Targets)
	}
	rec := h.do(http.MethodPut, "/api/targets/sector", `{"targets": [{"bucket": "fixed income", "target_pct": "40"},
		{"bucket": "Cash", "target_pct": "20"}, {"bucket": "Multi-sector fund", "target_pct": "30.5"}]}`, h.a)
	wantStatus(t, rec, http.StatusOK, "")
	wantStatus(t, h.do(http.MethodPut, "/api/targets/currency", `{"targets": [{"bucket": "cad", "target_pct": "100"}]}`, h.a),
		http.StatusOK, "")
	got = decodeJSON[list](t, h.do(http.MethodGet, "/api/targets", "", h.a))
	if s := got.Targets["sector"]; len(s) != 3 || s[0].Bucket != "Fixed income" || s[2].Bucket != "Cash" ||
		got.Targets["currency"][0].Bucket != "CAD" {
		t.Fatalf("targets %+v", got.Targets)
	}

	// Total 1,552.50 (see allocation_test.go); sector targets sum to 90.5%: flagged.
	rep := decodeJSON[holdings.AllocationReport](t, h.do(http.MethodGet, "/api/allocation", "", h.a))
	var sector, region allocation.Dimension
	for _, d := range rep.Dimensions {
		switch d.Key {
		case allocation.Sector:
			sector = d
		case allocation.Region:
			region = d
		}
	}
	if sector.Targets == nil || sector.Targets.Flag != allocation.FlagTargetsNot100 || region.Targets != nil {
		t.Fatalf("sector targets %+v, region %+v", sector.Targets, region.Targets)
	}
	dEq(t, "target sum", &sector.Targets.SumPct, "90.5")
	fi := bucket(t, rep, allocation.Sector, "Fixed income") // the GIC, 500
	dEq(t, "target", fi.Target, "0.4")
	dEq(t, "variance share", fi.VarianceShare, "-0.077939") // 0.322061 - 0.40
	dEq(t, "variance value", fi.VarianceValue, "-121.00")   // 500 - 0.40 x 1,552.50
	u := bucket(t, rep, allocation.Sector, allocation.Unclassified)
	dEq(t, "no target is 0", u.Target, "0")
	if b := bucket(t, rep, allocation.Region, "Canada"); b.Target != nil {
		t.Errorf("region without targets has a target %v", b.Target)
	}
	// Targets apply to every scope: the one-account scope compares against its own total.
	one := decodeJSON[holdings.AllocationReport](t, h.do(http.MethodGet, "/api/allocation?scope=account:"+nonr.String(), "", h.a))
	c := bucket(t, one, allocation.Sector, "Cash")
	dEq(t, "one account cash variance", c.VarianceValue, "89.20") // 151.50 - 0.20 x 311.50

	// Validation, then clearing; another user sees none of it.
	for _, c := range []struct{ path, body, want string }{
		{"sector", `{"targets": [{"bucket": "Technology", "target_pct": "10"}]}`, "targets[0].bucket"},
		{"sector", `{"targets": [{"bucket": "Cash", "target_pct": "10"}, {"bucket": "cash", "target_pct": "5"}]}`, "listed twice"},
		{"sector", `{"targets": [{"bucket": "Cash", "target_pct": "101"}]}`, "between 0 and 100"},
		{"sector", `{"targets": [{"bucket": "Cash", "target_pct": "-1"}]}`, "between 0 and 100"},
		{"sector", `{"targets": [{"bucket": "Cash", "target_pct": "1.00001"}]}`, "4 decimal places"},
		{"sector", `{"targets": [{"bucket": "Cash"}]}`, "is required"},
		{"currency", `{"targets": [{"bucket": "XYZ", "target_pct": "1"}]}`, "not a known currency"},
		{"currency", `{"targets": [{"bucket": "Dollars", "target_pct": "1"}]}`, "currency code"},
	} {
		rec := h.do(http.MethodPut, "/api/targets/"+c.path, c.body, h.a)
		wantStatus(t, rec, http.StatusUnprocessableEntity, "")
		if e := decodeJSON[map[string]string](t, rec); e["error"] != "validation_failed" || !strings.Contains(e["message"], c.want) {
			t.Errorf("%s: %v, want %q", c.body, e, c.want)
		}
	}
	wantStatus(t, h.do(http.MethodPut, "/api/targets/industry", `{"targets": []}`, h.a), http.StatusNotFound, "not_found")
	if s := decodeJSON[list](t, h.do(http.MethodGet, "/api/targets", "", h.a)).Targets["sector"]; len(s) != 3 {
		t.Errorf("a refused update changed the targets: %+v", s)
	}
	b := h.secondUser()
	if got := decodeJSON[list](t, h.do(http.MethodGet, "/api/targets", "", b)); len(got.Targets["sector"]) != 0 {
		t.Errorf("user B sees %+v", got.Targets)
	}
	wantStatus(t, h.do(http.MethodPut, "/api/targets/sector", `{"targets": []}`, h.a), http.StatusOK, "")
	if s := decodeJSON[list](t, h.do(http.MethodGet, "/api/targets", "", h.a)).Targets["sector"]; len(s) != 0 {
		t.Errorf("not cleared: %+v", s)
	}
	// Nothing is deleted (NFR-3): the cleared sector rows stay, superseded.
	var all, active int
	if err := h.store.Pool.QueryRow(context.Background(), `SELECT count(*), count(*) FILTER (WHERE superseded_at IS NULL)
		FROM core.allocation_targets`).Scan(&all, &active); err != nil || all != 4 || active != 1 {
		t.Errorf("rows %d, active %d, %v; want 4 and 1 (the currency target)", all, active, err)
	}
	wantStatus(t, h.do(http.MethodGet, "/api/targets", "", nil), http.StatusUnauthorized, "")
}
