package holdings

// Valuation on read (D-39): market value = quantity x latest price x latest rate to CAD, with its basis (NFR-2);
// Bank of Canada rates fill ledger rows without a broker rate and closes value in-kind transfers without a value.
// The user's price and FX overrides (FR-5, #29) take the place of the provider's value of their day, and of the current
// value while they are at least as recent as the newest provider value. The daily valuation cache arrives with M5 (D-13).

import (
	"sort"
	"time"
	_ "time/tzdata" // America/Toronto in a container without zoneinfo

	"github.com/google/uuid"
	"github.com/shopspring/decimal"

	"github.com/ombg/portfolio-tracker/services/api/internal/calc"
	"github.com/ombg/portfolio-tracker/services/api/internal/db/dbq"
	"github.com/ombg/portfolio-tracker/services/api/internal/marketdata"
)

// Market-value reasons: why a held position has no market value. Never shown as 0 (NFR-4).
const (
	NoPrice        = "no_price"        // the provider has no price for it yet
	NoFX           = "no_fx"           // its price currency has no rate to CAD yet
	MissingHistory = "missing_history" // more shares left than the ledger held (negative_holding)
)

// SourceOverride is the price or FX source of a user's override (FR-5).
const SourceOverride = "override"

// toronto is where both exchanges close; an override's day ends at the close (16:00) for staleness (D-3).
var toronto = func() *time.Location {
	l, err := time.LoadLocation("America/Toronto")
	if err != nil {
		panic(err)
	}
	return l
}()

func closeTime(day time.Time) time.Time {
	return time.Date(day.Year(), day.Month(), day.Day(), 16, 0, 0, 0, toronto).UTC()
}

func dayIn(t time.Time) time.Time {
	y, m, d := t.In(toronto).Date()
	return time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
}

// OverrideRef names the override a value comes from (rule 5).
type OverrideRef struct {
	ID     uuid.UUID `json:"id"`
	Date   string    `json:"date"`
	Reason string    `json:"reason"`
}

const (
	rateLookback = 7 * 24 * time.Hour // a weekend or holiday has no Bank of Canada rate (D-6)
	valuePlaces  = 6
)

// Basis says where a market value comes from (NFR-2, FR-6): price, its source and time, and the FX rate used.
type Basis struct {
	Price           decimal.Decimal  `json:"price"`
	PriceCurrency   string           `json:"price_currency"`
	PriceSource     string           `json:"price_source"` // yahoo | override | principal (GICs, D-26)
	PriceKind       string           `json:"price_kind"`   // intraday | close | principal
	PriceObservedAt *time.Time       `json:"price_observed_at"`
	PriceOverride   *OverrideRef     `json:"price_override"`
	Stale           *bool            `json:"stale"`   // null when market-data could not say (unavailable)
	FXRate          *decimal.Decimal `json:"fx_rate"` // null for a CAD price
	FXSource        string           `json:"fx_source,omitempty"`
	FXObservedAt    *time.Time       `json:"fx_observed_at"`
	FXOverride      *OverrideRef     `json:"fx_override"`
}

type closeKey struct {
	security string
	day      time.Time
}

type closeVal struct {
	price    decimal.Decimal
	currency string
}

// inputs is the market data one request uses, read in the same RLS transaction as the ledger.
type inputs struct {
	daily       map[string][]dbq.DailyRatesToCADRow // per currency, by date; overrides replace their day
	latestFX    map[string]dbq.LatestRatesToCADRow  // effective: an override when it is as recent
	fxRef       map[string]*OverrideRef
	prices      map[uuid.UUID]LatestPrice // effective: an override when it is as recent
	priceRef    map[uuid.UUID]*OverrideRef
	priceOv     map[uuid.UUID][]dbq.ActivePriceOverridesRow // per security, by day
	closes      map[closeKey]closeVal
	staleBefore map[string]time.Time // per calendar; nil when market-data did not answer
}

func newInputs() *inputs {
	return &inputs{daily: map[string][]dbq.DailyRatesToCADRow{}, latestFX: map[string]dbq.LatestRatesToCADRow{},
		fxRef: map[string]*OverrideRef{}, prices: map[uuid.UUID]LatestPrice{}, priceRef: map[uuid.UUID]*OverrideRef{},
		priceOv: map[uuid.UUID][]dbq.ActivePriceOverridesRow{}, closes: map[closeKey]closeVal{}}
}

func ref(id uuid.UUID, day time.Time, reason string) *OverrideRef {
	return &OverrideRef{ID: id, Date: day.Format(time.DateOnly), Reason: reason}
}

// applyPriceOverrides makes a security's newest override its current price while it is at least as recent as the
// newest provider price (D-39), and keeps the overrides by day for closes.
func (m *inputs) applyPriceOverrides(rows []dbq.ActivePriceOverridesRow) {
	for _, o := range rows {
		m.priceOv[o.SecurityID] = append(m.priceOv[o.SecurityID], o)
	}
	for id, os := range m.priceOv {
		o := os[len(os)-1]
		if p, ok := m.prices[id]; ok && o.PriceDate.Before(dayIn(p.ObservedAt)) {
			continue
		}
		m.prices[id] = LatestPrice{Price: o.Price, Currency: o.Currency, ObservedAt: closeTime(o.PriceDate),
			Source: SourceOverride, Kind: "close"}
		m.priceRef[id] = ref(o.ID, o.PriceDate, o.Reason)
	}
}

// applyFXOverrides puts each override in place of that day's Bank of Canada rate, and makes a currency's newest one
// its current rate while it is at least as recent as the newest provider rate.
func (m *inputs) applyFXOverrides(rows []dbq.ActiveFXOverridesRow) {
	newest := map[string]dbq.ActiveFXOverridesRow{}
	for _, o := range rows {
		newest[o.Base] = o // rows come by currency and day
		row := dbq.DailyRatesToCADRow{Base: o.Base, RateDate: o.RateDate, Rate: o.Rate, Source: SourceOverride}
		rs := m.daily[o.Base]
		i := sort.Search(len(rs), func(i int) bool { return !rs[i].RateDate.Before(o.RateDate) })
		if i < len(rs) && rs[i].RateDate.Equal(o.RateDate) {
			rs[i] = row
		} else {
			rs = append(rs[:i], append([]dbq.DailyRatesToCADRow{row}, rs[i:]...)...)
		}
		m.daily[o.Base] = rs
	}
	for base, o := range newest {
		if r, ok := m.latestFX[base]; ok && o.RateDate.Before(dayIn(r.ObservedAt)) {
			continue
		}
		m.latestFX[base] = dbq.LatestRatesToCADRow{Base: base, Rate: o.Rate, Source: SourceOverride,
			ObservedAt: closeTime(o.RateDate), Kind: "daily"}
		m.fxRef[base] = ref(o.ID, o.RateDate, o.Reason)
	}
}

// closeOverride is the user's newest price override on day or in the week before it, if any.
func (m *inputs) closeOverride(id uuid.UUID, day time.Time) *dbq.ActivePriceOverridesRow {
	os := m.priceOv[id]
	i := sort.Search(len(os), func(i int) bool { return os[i].PriceDate.After(day) }) - 1
	if i < 0 || day.Sub(os[i].PriceDate) > 6*24*time.Hour {
		return nil
	}
	return &os[i]
}

// dailyRate is the rate of day (an override, else the Bank of Canada's), else of the last business day in the week
// before (D-6).
func (m *inputs) dailyRate(currency string, day time.Time) *dbq.DailyRatesToCADRow {
	rs := m.daily[currency]
	i := sort.Search(len(rs), func(i int) bool { return rs[i].RateDate.After(day) }) - 1
	if i < 0 || day.Sub(rs[i].RateDate) > rateLookback {
		return nil
	}
	return &rs[i]
}

func (m *inputs) rateOn(currency string, day time.Time) *decimal.Decimal {
	if r := m.dailyRate(currency, day); r != nil {
		return &r.Rate
	}
	return nil
}

func (m *inputs) close(securityID string, day time.Time) (*decimal.Decimal, string) {
	c, ok := m.closes[closeKey{securityID, day}]
	if !ok {
		return nil, ""
	}
	return &c.price, c.currency
}

func (m *inputs) options() calc.Options {
	return calc.Options{RateToCAD: m.rateOn, Close: m.close}
}

// value is a position's market value in CAD now, or why it has none.
func (st *state) value(p *calc.Position) (*decimal.Decimal, string, *Basis) {
	if !p.Open() {
		return nil, "", nil
	}
	if p.Quantity.IsNegative() || hasFlag(p, calc.FlagNegativeHolding) {
		return nil, MissingHistory, nil
	}
	sec := st.securities[uuid.MustParse(p.SecurityID)]
	var b Basis
	if sec.Type != nil && *sec.Type == "gic" {
		b = Basis{Price: decimal.NewFromInt(1), PriceCurrency: sec.TradingCurrency, PriceSource: "principal",
			PriceKind: "principal"}
		f := false
		b.Stale = &f
	} else {
		lp, ok := st.market.prices[sec.ID]
		if !ok {
			return nil, NoPrice, nil
		}
		at := lp.ObservedAt
		b = Basis{Price: lp.Price, PriceCurrency: lp.Currency, PriceSource: lp.Source, PriceKind: lp.Kind,
			PriceObservedAt: &at, PriceOverride: st.market.priceRef[sec.ID]}
		if st.market.staleBefore != nil && sec.Exchange != nil {
			if before, ok := st.market.staleBefore[marketdata.CalendarOf(*sec.Exchange)]; ok {
				stale := at.Before(before)
				b.Stale = &stale
			}
		}
	}
	fx := decimal.NewFromInt(1)
	if b.PriceCurrency != "CAD" {
		r, ok := st.market.latestFX[b.PriceCurrency]
		if !ok {
			return nil, NoFX, &b
		}
		at := r.ObservedAt
		fx, b.FXRate, b.FXSource, b.FXObservedAt = r.Rate, &r.Rate, r.Source, &at
		b.FXOverride = st.market.fxRef[b.PriceCurrency]
	}
	mv := p.Quantity.Mul(b.Price).Mul(fx).Round(valuePlaces)
	return &mv, "", &b
}

func hasFlag(p *calc.Position, code string) bool {
	for _, f := range p.Flags {
		if f.Code == code {
			return true
		}
	}
	return false
}

// rowRate is the rate to CAD a ledger row is converted with, and where it comes from (D-6, D-37).
func (st *state) rowRate(currency string, broker *decimal.Decimal, day time.Time) (*decimal.Decimal, string) {
	switch {
	case currency == "CAD":
		return nil, ""
	case broker != nil:
		return broker, "broker"
	}
	if r := st.market.dailyRate(currency, day); r != nil {
		if r.Source == SourceOverride {
			return &r.Rate, SourceOverride
		}
		return &r.Rate, "boc"
	}
	return nil, ""
}

// weigh sets each valued position's share of the scope's priced market value.
func weigh(ps []*Position) {
	total := decimal.Zero
	for _, p := range ps {
		if p.MarketValue != nil {
			total = total.Add(*p.MarketValue)
		}
	}
	if !total.IsPositive() {
		return
	}
	for _, p := range ps {
		if p.MarketValue != nil {
			w := p.MarketValue.DivRound(total, valuePlaces)
			p.Weight = &w
		}
	}
}
