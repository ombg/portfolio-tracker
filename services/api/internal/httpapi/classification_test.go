package httpapi

import (
	"context"
	"net/http"
	"testing"

	"github.com/google/uuid"

	"github.com/ombg/portfolio-tracker/services/api/internal/classify"
	"github.com/ombg/portfolio-tracker/services/api/internal/holdings"
	"github.com/ombg/portfolio-tracker/services/api/internal/overrides"
)

// Classification overrides (#38, FR-5, AC-13, D-42): per user with a reason, applied over the provider's type and the
// defaults, superseded (never deleted) on removal; the security master is never changed.

func (h *holdingsHarness) classification(sec uuid.UUID, cookie *http.Cookie) classify.Classification {
	h.t.Helper()
	rec := h.do(http.MethodGet, "/api/securities/"+sec.String(), "", cookie)
	wantStatus(h.t, rec, http.StatusOK, "")
	return decodeJSON[holdings.SecurityDetail](h.t, rec).Classification
}

func wantValue(t *testing.T, field string, got classify.Value, value, basis, without string) {
	t.Helper()
	s := func(p *string) string {
		if p == nil {
			return ""
		}
		return *p
	}
	if s(got.Value) != value || got.Basis != basis || s(got.WithoutOverride) != without {
		t.Errorf("%s = (%q, %s, %q), want (%q, %s, %q)", field, s(got.Value), got.Basis, s(got.WithoutOverride),
			value, basis, without)
	}
}

func TestClassificationOverrides(t *testing.T) {
	h := newOverridesHarness(t)
	h.seedPortfolio() // S1 is listed on the TSX and not classified yet (type NULL)

	c := h.classification(secS1, h.a)
	wantValue(t, "type", c.Type, "", classify.BasisNone, "")
	wantValue(t, "sector", c.Sector, "", classify.BasisNone, "")
	wantValue(t, "country", c.Country, "CA", classify.BasisDefault, "CA")
	wantValue(t, "region", c.Region, "Canada", classify.BasisDefault, "Canada")
	wantValue(t, "gic sector", h.classification(secG, h.a).Sector, "Fixed income", classify.BasisDefault, "Fixed income")

	post := func(field, value, reason string) overrides.Classification {
		t.Helper()
		rec := h.do(http.MethodPost, "/api/overrides/classification", `{"security_id": "`+secS1.String()+
			`", "field": "`+field+`", "value": "`+value+`", "reason": "`+reason+`"}`, h.a)
		wantStatus(t, rec, http.StatusCreated, "")
		return decodeJSON[overrides.Classification](t, rec)
	}
	typ := post("type", "ETF", "fund facts")
	if typ.Value != "etf" || typ.Field != "type" || typ.Reason != "fund facts" {
		t.Errorf("created %+v", typ)
	}
	post("region", "Canada", "first guess")
	region := post("region", "international developed", "holds EAFE stocks") // supersedes the first

	c = h.classification(secS1, h.a)
	wantValue(t, "type", c.Type, "etf", classify.BasisOverride, "")
	if c.Type.OverrideID == nil || *c.Type.OverrideID != typ.ID.String() {
		t.Errorf("type override id %v, want %s", c.Type.OverrideID, typ.ID)
	}
	wantValue(t, "sector", c.Sector, "Multi-sector fund", classify.BasisDefault, "Multi-sector fund")
	wantValue(t, "region", c.Region, "International developed", classify.BasisOverride, "Canada")
	l := decodeJSON[overrideList[overrides.Classification]](t,
		h.do(http.MethodGet, "/api/overrides/classification?security_id="+secS1.String(), "", h.a))
	if len(l.Overrides) != 3 || l.Overrides[0].SupersededAt != nil || l.Overrides[1].SupersededAt != nil ||
		l.Overrides[2].SupersededAt == nil || l.Overrides[2].Reason != "first guess" {
		t.Fatalf("list %+v", l.Overrides)
	}
	if l.Overrides[0].Security.Symbol == nil || *l.Overrides[0].Security.Symbol != "QZGR" {
		t.Errorf("security ref %+v", l.Overrides[0].Security)
	}

	// Removing one supersedes it; the value without it returns. The master's type was never touched.
	wantStatus(t, h.do(http.MethodDelete, "/api/overrides/classification/"+typ.ID.String(), "", h.a), http.StatusNoContent, "")
	wantStatus(t, h.do(http.MethodDelete, "/api/overrides/classification/"+typ.ID.String(), "", h.a), http.StatusNotFound, "not_found")
	c = h.classification(secS1, h.a)
	wantValue(t, "type", c.Type, "", classify.BasisNone, "")
	wantValue(t, "sector", c.Sector, "", classify.BasisNone, "")
	wantValue(t, "region", c.Region, "International developed", classify.BasisOverride, "Canada")
	var masterType *string
	if err := h.store.Pool.QueryRow(context.Background(), "SELECT security_type FROM core.securities WHERE id = $1",
		secS1).Scan(&masterType); err != nil || masterType != nil {
		t.Errorf("security master type %v, %v; want NULL", masterType, err)
	}
	if n := len(decodeJSON[overrideList[overrides.Classification]](t,
		h.do(http.MethodGet, "/api/overrides/classification", "", h.a)).Overrides); n != 3 {
		t.Errorf("%d overrides after removal, want 3 (rows stay)", n)
	}

	// Another user holding the same security sees none of this and cannot remove it (FR-1).
	b := h.secondUser()
	userB := h.userID("second@example.test")
	acctB := uuid.MustParse("21000000-0000-0000-0000-0000000000b1")
	h.account(userB, acctB, "Second TFSA", "TFSA", "self_directed", true)
	h.tx(userB, acctB, "BUY", "2025-05-05", &secS1, "1", "10", "-10")
	wantValue(t, "B's region", h.classification(secS1, b).Region, "Canada", classify.BasisDefault, "Canada")
	if l := decodeJSON[overrideList[overrides.Classification]](t,
		h.do(http.MethodGet, "/api/overrides/classification", "", b)); len(l.Overrides) != 0 {
		t.Errorf("leaks to user B: %+v", l.Overrides)
	}
	wantStatus(t, h.do(http.MethodDelete, "/api/overrides/classification/"+region.ID.String(), "", b), http.StatusNotFound, "not_found")
}

func TestClassificationOverrideValidation(t *testing.T) {
	h := newOverridesHarness(t)
	h.seedPortfolio()
	h.security(secB, "SYNTHETIC OTHER CORP", "QZOT", "") // in the master, not in user A's ledger
	body := func(sec uuid.UUID, field, value, reason string) string {
		return `{"security_id": "` + sec.String() + `", "field": "` + field + `", "value": "` + value +
			`", "reason": "` + reason + `"}`
	}
	for _, c := range []struct{ body, field string }{
		{body(secS1, "sector", "Technology", "r"), "value"}, // a provider name, not a GICS sector (D-9)
		{body(secS1, "country", "Canada", "r"), "value"},
		{body(secS1, "name", "X", "r"), "field"},
		{body(secS1, "region", "Canada", "  "), "reason"},
		{body(secG, "type", "stock", "r"), "field"}, // a GIC stays a GIC (D-26)
		{body(secB, "sector", "Energy", "r"), "security_id"},
	} {
		rec := h.do(http.MethodPost, "/api/overrides/classification", c.body, h.a)
		wantStatus(t, rec, http.StatusUnprocessableEntity, "")
		if got := decodeJSON[map[string]string](t, rec); got["field"] != c.field {
			t.Errorf("%s: %v, want field %q", c.body, got, c.field)
		}
	}
	wantStatus(t, h.do(http.MethodGet, "/api/overrides/classification?security_id=x", "", h.a), http.StatusBadRequest, "bad_request")
	wantStatus(t, h.do(http.MethodGet, "/api/overrides/classification", "", nil), http.StatusUnauthorized, "")
}
