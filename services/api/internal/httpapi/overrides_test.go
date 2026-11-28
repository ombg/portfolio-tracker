package httpapi

import (
	"net/http"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/shopspring/decimal"

	"github.com/ombg/portfolio-tracker/services/api/internal/holdings"
	"github.com/ombg/portfolio-tracker/services/api/internal/market"
	"github.com/ombg/portfolio-tracker/services/api/internal/marketdata"
	"github.com/ombg/portfolio-tracker/services/api/internal/overrides"
)

// Price and FX overrides (#29, FR-5, AC-13, D-39): stored per user with a reason, used in place of the provider's
// value, and superseded (never deleted) on removal, which brings the provider value back.

type overrideList[T any] struct {
	Overrides []T `json:"overrides"`
}

func newOverridesHarness(t *testing.T) *holdingsHarness {
	h := newHoldingsHarness(t)
	now := time.Date(2025, 11, 27, 18, 0, 0, 0, time.UTC)
	h.deps.Overrides = &overrides.Store{Pool: h.store.Pool, Now: func() time.Time { return now }}
	body, code := runningStatus, http.StatusOK // stale_before: TSX 2025-11-27 17:00Z, US 2025-11-26 20:00Z
	srv := fakeMarketData(t, &body, &code)
	h.deps.Holdings.Market = marketdata.New(srv.URL, "synthetic-token")
	h.deps.MarketData = h.deps.Holdings.Market
	h.router = NewRouter(h.deps)
	return h
}

func (h *holdingsHarness) position(account, security uuid.UUID) holdings.Position {
	h.t.Helper()
	rec := h.do(http.MethodGet, "/api/holdings?scope=account:"+account.String(), "", h.a)
	wantStatus(h.t, rec, http.StatusOK, "")
	for _, p := range decodeJSON[holdings.Report](h.t, rec).Accounts[0].Positions {
		if p.Security.ID == security {
			return p
		}
	}
	h.t.Fatalf("no position %s in %s", security, account)
	return holdings.Position{}
}

func TestPriceOverrideValuesAnUnpricedSecurityUntilRemoved(t *testing.T) {
	h := newOverridesHarness(t)
	h.seedPortfolio()
	h.security(secU, "SYNTHETIC UNPRICED CORP", "QZUP", "")
	h.tx(h.userA, tfsa, "BUY", "2025-03-03", &secU, "2", "10", "-20")

	if p := h.position(tfsa, secU); p.MarketValue != nil || p.MarketValueReason != holdings.NoPrice {
		t.Fatalf("before: %v %q", p.MarketValue, p.MarketValueReason)
	}
	rec := h.do(http.MethodPost, "/api/overrides/prices", `{"security_id": "`+secU.String()+
		`", "date": "2025-11-27", "price": "12.50", "reason": "  Delisted on Yahoo; broker statement  "}`, h.a)
	wantStatus(t, rec, http.StatusCreated, "")
	o := decodeJSON[overrides.Price](t, rec)
	if o.Currency != "CAD" || o.Reason != "Delisted on Yahoo; broker statement" || o.Date != "2025-11-27" {
		t.Errorf("created %+v", o)
	}

	p := h.position(tfsa, secU)
	dEq(t, "overridden market value", p.MarketValue, "25") // 2 x 12.50
	b := p.Valuation
	if b == nil || b.PriceSource != holdings.SourceOverride || b.PriceOverride == nil || b.PriceOverride.ID != o.ID ||
		b.PriceOverride.Reason != o.Reason || b.Stale == nil || *b.Stale {
		t.Errorf("basis %+v override %+v", b, b.PriceOverride)
	}
	st := decodeJSON[market.Status](t, h.do(http.MethodGet, "/api/market/status", "", h.a))
	for _, u := range st.Unpriced {
		if u.ID == secU {
			t.Errorf("a security with a price override is not unpriced")
		}
	}

	// Removing supersedes: the row stays, listed with superseded_at, and the provider value (none) returns.
	wantStatus(t, h.do(http.MethodDelete, "/api/overrides/prices/"+o.ID.String(), "", h.a), http.StatusNoContent, "")
	if p := h.position(tfsa, secU); p.MarketValue != nil || p.MarketValueReason != holdings.NoPrice {
		t.Errorf("after removal: %v %q", p.MarketValue, p.MarketValueReason)
	}
	l := decodeJSON[overrideList[overrides.Price]](t, h.do(http.MethodGet, "/api/overrides/prices?security_id="+
		secU.String(), "", h.a))
	if len(l.Overrides) != 1 || l.Overrides[0].SupersededAt == nil || l.Overrides[0].Security.Symbol == nil ||
		*l.Overrides[0].Security.Symbol != "QZUP" {
		t.Errorf("list after removal %+v", l.Overrides)
	}
	wantStatus(t, h.do(http.MethodDelete, "/api/overrides/prices/"+o.ID.String(), "", h.a), http.StatusNotFound, "not_found")
}

func TestPriceOverrideAgainstProviderPrices(t *testing.T) {
	h := newOverridesHarness(t)
	h.seedPortfolio()
	h.exec(`INSERT INTO market.prices (security_id, kind, trade_date, observed_at, price, currency, source) VALUES
		($1, 'intraday', '2025-11-27', '2025-11-27 17:30Z', 25, 'CAD', 'yahoo')`, secS1)
	post := func(date, price string) overrides.Price {
		rec := h.do(http.MethodPost, "/api/overrides/prices", `{"security_id": "`+secS1.String()+`", "date": "`+date+
			`", "price": "`+price+`", "reason": "synthetic check"}`, h.a)
		wantStatus(t, rec, http.StatusCreated, "")
		return decodeJSON[overrides.Price](t, rec)
	}
	// Older than the newest provider price: the provider's stays current.
	post("2025-11-26", "24")
	if p := h.position(tfsa, secS1); p.Valuation.PriceSource != "yahoo" {
		t.Errorf("older override won: %+v", p.Valuation)
	}
	dEq(t, "provider value", h.position(tfsa, secS1).MarketValue, "250")
	// Same day as the newest provider price: the user's wins (D-39).
	first := post("2025-11-27", "26")
	dEq(t, "override value", h.position(tfsa, secS1).MarketValue, "260")
	// A second override of the same day supersedes the first.
	second := post("2025-11-27", "26.5")
	dEq(t, "replaced override value", h.position(tfsa, secS1).MarketValue, "265")
	l := decodeJSON[overrideList[overrides.Price]](t, h.do(http.MethodGet, "/api/overrides/prices", "", h.a))
	active := 0
	for _, o := range l.Overrides {
		if o.SupersededAt == nil {
			active++
		}
		if o.ID == first.ID && o.SupersededAt == nil {
			t.Errorf("first override of the day still active")
		}
	}
	if len(l.Overrides) != 3 || active != 2 || l.Overrides[0].ID != second.ID {
		t.Errorf("list %+v", l.Overrides)
	}
	// Removing the same-day override: the older one does not beat the provider, so Yahoo returns.
	wantStatus(t, h.do(http.MethodDelete, "/api/overrides/prices/"+second.ID.String(), "", h.a), http.StatusNoContent, "")
	if p := h.position(tfsa, secS1); p.Valuation.PriceSource != "yahoo" || !p.MarketValue.Equal(dec("250")) {
		t.Errorf("after removal %v %+v", p.MarketValue, p.Valuation)
	}
}

func TestPriceOverrideValuesAnInKindTransferWithoutClose(t *testing.T) {
	h := newOverridesHarness(t)
	h.seedPortfolio()
	h.security(secW, "SYNTHETIC TRANSFER FUND", "QZTW", "")
	h.tx(h.userA, tfsa, "TRANSFER_IN", "2025-06-02", &secW, "2", "", "0")
	if p := h.position(tfsa, secW); p.BookValueCAD != nil {
		t.Fatalf("no close yet: cost should be unknown, got %v", p.BookValueCAD)
	}
	// The user's close of the Friday before values it, labelled estimated (D-23, D-31).
	wantStatus(t, h.do(http.MethodPost, "/api/overrides/prices", `{"security_id": "`+secW.String()+
		`", "date": "2025-05-30", "price": "11", "reason": "transfer statement"}`, h.a), http.StatusCreated, "")
	p := h.position(tfsa, secW)
	dEq(t, "estimated cost from override", p.BookValueCAD, "22")
	if len(p.Flags) != 1 || p.Flags[0].Code != "estimated_cost" {
		t.Errorf("flags %+v", p.Flags)
	}
}

func TestFXOverride(t *testing.T) {
	h := newOverridesHarness(t)
	h.seedPortfolio()
	h.exec(`INSERT INTO core.securities (id, name, trading_currency) VALUES ($1, 'ZEDCO VALUE INC', 'USD')
		ON CONFLICT (id) DO NOTHING`, secV)
	h.exec(`INSERT INTO core.security_symbols (security_id, symbol, exchange) SELECT $1, 'ZZVL', 'US'
		WHERE NOT EXISTS (SELECT 1 FROM core.security_symbols WHERE security_id = $1)`, secV)
	h.exec(`INSERT INTO core.transactions (user_id, account_id, type, trade_date, security_id, quantity, price,
		net_amount, currency, origin, natural_key) VALUES
		($1, $2, 'BUY', '2025-03-03', $3, 4, 50, -200, 'USD', 'manual', repeat('7', 64))`, h.userA, nonr, secV)
	h.exec(`INSERT INTO market.prices (security_id, kind, trade_date, observed_at, price, currency, source) VALUES
		($1, 'close', '2025-11-26', '2025-11-26 21:00Z', 60, 'USD', 'yahoo')`, secV)
	h.exec(`INSERT INTO market.fx_rates (base, quote, kind, rate_date, observed_at, rate, source) VALUES
		('USD', 'CAD', 'daily', '2025-03-03', '2025-03-03 21:30Z', 1.43, 'boc'),
		('USD', 'CAD', 'daily', '2025-11-26', '2025-11-26 21:30Z', 1.40, 'boc')`)

	// The trade date's rate: the override replaces the Bank of Canada's for that day.
	rec := h.do(http.MethodPost, "/api/overrides/fx", `{"base": "usd", "date": "2025-03-03", "rate": "1.5",
		"reason": "broker confirmation"}`, h.a)
	wantStatus(t, rec, http.StatusCreated, "")
	trade := decodeJSON[overrides.FX](t, rec)
	if trade.Base != "USD" || trade.Quote != "CAD" {
		t.Errorf("created %+v", trade)
	}
	p := h.position(nonr, secV)
	dEq(t, "cost with the overridden trade-date rate", p.BookValueCAD, "300") // 200 x 1.5
	dEq(t, "value at the provider's latest rate", p.MarketValue, "336")       // 4 x 60 x 1.40
	d := decodeJSON[holdings.SecurityDetail](t, h.do(http.MethodGet, "/api/securities/"+secV.String(), "", h.a))
	if r := d.Transactions[0]; r.FXSource != holdings.SourceOverride || !r.FXRate.Equal(dec("1.5")) {
		t.Errorf("ledger row rate %v %q", r.FXRate, r.FXSource)
	}

	// Today's rate: newer than the provider's latest, so current values use it.
	rec = h.do(http.MethodPost, "/api/overrides/fx", `{"base": "USD", "quote": "CAD", "date": "2025-11-27",
		"rate": "1.25", "reason": "synthetic check"}`, h.a)
	wantStatus(t, rec, http.StatusCreated, "")
	now := decodeJSON[overrides.FX](t, rec)
	p = h.position(nonr, secV)
	dEq(t, "value at the overridden rate", p.MarketValue, "300") // 4 x 60 x 1.25
	if b := p.Valuation; b.FXSource != holdings.SourceOverride || b.FXOverride == nil || b.FXOverride.ID != now.ID {
		t.Errorf("basis %+v", b)
	}

	for _, id := range []uuid.UUID{trade.ID, now.ID} {
		wantStatus(t, h.do(http.MethodDelete, "/api/overrides/fx/"+id.String(), "", h.a), http.StatusNoContent, "")
	}
	p = h.position(nonr, secV)
	dEq(t, "cost back on BoC", p.BookValueCAD, "286")
	dEq(t, "value back on BoC", p.MarketValue, "336")
	if l := decodeJSON[overrideList[overrides.FX]](t, h.do(http.MethodGet, "/api/overrides/fx", "", h.a)); len(l.Overrides) != 2 ||
		l.Overrides[0].SupersededAt == nil || l.Overrides[1].SupersededAt == nil {
		t.Errorf("fx list after removal %+v", l.Overrides)
	}
}

func TestOverrideValidation(t *testing.T) {
	h := newOverridesHarness(t)
	h.seedPortfolio()
	h.security(secB, "SYNTHETIC OTHER CORP", "QZOT", "") // in the master, not in user A's ledger
	price := func(body string) string { return `{"security_id": "` + secS1.String() + `", ` + body + `}` }
	cases := []struct {
		path, body, field string
	}{
		{"prices", price(`"date": "2025-11-27", "price": "10", "reason": "   "`), "reason"},
		{"prices", price(`"date": "2025-11-27", "price": "0", "reason": "r"`), "price"},
		{"prices", price(`"date": "2025-11-27", "price": "-1", "reason": "r"`), "price"},
		{"prices", price(`"date": "2025-11-27", "reason": "r"`), "price"},
		{"prices", price(`"date": "2025-11-28", "price": "10", "reason": "r"`), "date"}, // tomorrow in Toronto
		{"prices", price(`"date": "27.11.2025", "price": "10", "reason": "r"`), "date"},
		{"prices", `{"security_id": "` + secG.String() + `", "date": "2025-11-27", "price": "1", "reason": "r"}`, "security_id"},
		{"prices", `{"security_id": "` + secB.String() + `", "date": "2025-11-27", "price": "1", "reason": "r"}`, "security_id"},
		{"fx", `{"base": "CAD", "date": "2025-11-27", "rate": "1", "reason": "r"}`, "base"},
		{"fx", `{"base": "XYZ", "date": "2025-11-27", "rate": "1", "reason": "r"}`, "base"},
		{"fx", `{"base": "USD", "quote": "EUR", "date": "2025-11-27", "rate": "1", "reason": "r"}`, "quote"},
		{"fx", `{"base": "USD", "date": "2025-11-27", "rate": "0", "reason": "r"}`, "rate"},
	}
	for _, c := range cases {
		rec := h.do(http.MethodPost, "/api/overrides/"+c.path, c.body, h.a)
		wantStatus(t, rec, http.StatusUnprocessableEntity, "")
		if got := decodeJSON[map[string]string](t, rec); got["error"] != "validation_failed" || got["field"] != c.field {
			t.Errorf("%s: %v, want field %q", c.body, got, c.field)
		}
	}
	wantStatus(t, h.do(http.MethodPost, "/api/overrides/fx", `{"base": "USD", "note": "x"}`, h.a), http.StatusBadRequest, "bad_request")
	wantStatus(t, h.do(http.MethodGet, "/api/overrides/prices?security_id=nope", "", h.a), http.StatusBadRequest, "bad_request")
	wantStatus(t, h.do(http.MethodDelete, "/api/overrides/fx/not-a-uuid", "", h.a), http.StatusNotFound, "not_found")
	wantStatus(t, h.do(http.MethodGet, "/api/overrides/prices", "", nil), http.StatusUnauthorized, "")
}

func TestOverridesAreIsolatedBetweenUsers(t *testing.T) {
	h := newOverridesHarness(t)
	h.seedPortfolio()
	b := h.secondUser()
	userB := h.userID("second@example.test")
	acctB := uuid.MustParse("21000000-0000-0000-0000-0000000000b1")
	h.account(userB, acctB, "Second TFSA", "TFSA", "self_directed", true)
	h.tx(userB, acctB, "BUY", "2025-05-05", &secS1, "1", "10", "-10") // both hold S1

	rec := h.do(http.MethodPost, "/api/overrides/prices", `{"security_id": "`+secS1.String()+
		`", "date": "2025-11-27", "price": "99", "reason": "user A only"}`, h.a)
	wantStatus(t, rec, http.StatusCreated, "")
	o := decodeJSON[overrides.Price](t, rec)
	wantStatus(t, h.do(http.MethodPost, "/api/overrides/fx", `{"base": "USD", "date": "2025-11-27", "rate": "2",
		"reason": "user A only"}`, h.a), http.StatusCreated, "")

	// B sees none of A's overrides, cannot remove them, and B's value of S1 is not A's override.
	for _, path := range []string{"/api/overrides/prices", "/api/overrides/fx"} {
		if l := decodeJSON[overrideList[map[string]any]](t, h.do(http.MethodGet, path, "", b)); len(l.Overrides) != 0 {
			t.Errorf("%s leaks to user B: %+v", path, l.Overrides)
		}
	}
	wantStatus(t, h.do(http.MethodDelete, "/api/overrides/prices/"+o.ID.String(), "", b), http.StatusNotFound, "not_found")
	rep := decodeJSON[holdings.Report](t, h.do(http.MethodGet, "/api/holdings", "", b))
	if p := rep.Accounts[0].Positions[0]; p.MarketValue != nil || p.MarketValueReason != holdings.NoPrice {
		t.Errorf("user B valued with A's override: %v %+v", p.MarketValue, p.Valuation)
	}
	dEq(t, "user A still overridden", h.position(tfsa, secS1).MarketValue, "990")
}

func dec(v string) decimal.Decimal { return decimal.RequireFromString(v) }
