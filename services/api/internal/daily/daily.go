// Package daily values every account on every day (specs/calculations.md, Daily values; D-13, D-40): positions and
// cash from the ledger replay after each day, priced with that day's close (or the last before it, or the user's
// override) and converted to CAD with that day's rate, plus the day's external flows, income and fees. It is pure:
// callers pass the ledger and the market data and get rows; no database, no clock. Values nobody can know are left
// out with a flag on the day, never 0 (NFR-4).
package daily

import (
	"sort"
	"time"

	"github.com/shopspring/decimal"

	"github.com/ombg/portfolio-tracker/services/api/internal/calc"
)

// Day flags (data-quality.md, D-40).
const (
	FlagStalePrice     = "stale_price"     // the price used is more than 5 days older than the day
	FlagStaleFX        = "stale_fx"        // the rate used is more than 7 days older than the day
	FlagTradePrice     = "trade_price"     // no market price: valued at the last trade price in the ledger
	FlagNoValue        = "no_value"        // no price of any kind: left out of the value
	FlagFXMissing      = "fx_missing"      // no rate to CAD: left out of the value
	FlagMissingHistory = "missing_history" // more shares left than the ledger held: left out (negative_holding)
)

// Price and rate sources besides the provider's own.
const (
	SourceOverride  = "override"
	SourceTrade     = "trade"
	SourcePrincipal = "principal" // GICs at 1.00 (D-26)
	SourceBroker    = "broker"
)

const (
	staleDays   = 5
	staleFXDays = 7
	valuePlaces = 6
)

// Quote is a price of a security on a day (a close, today's intraday price, or the user's override), or a rate to
// CAD of a currency on a day.
type Quote struct {
	Day        time.Time
	Value      decimal.Decimal
	Currency   string // prices only
	Source     string
	ObservedAt time.Time
	OverrideID string // the override it comes from, if any (rule 5)
}

func (q Quote) override() bool { return q.Source == SourceOverride }

// Market holds the quotes of the user's securities and currencies.
type Market struct {
	prices map[string][]Quote // per security, by day
	rates  map[string][]Quote // per currency, by day
}

func NewMarket() *Market { return &Market{prices: map[string][]Quote{}, rates: map[string][]Quote{}} }

// AddPrice adds a quote for a security; AddRate one for a currency's rate to CAD. Call Done after the last one.
func (m *Market) AddPrice(securityID string, q Quote) {
	m.prices[securityID] = append(m.prices[securityID], q)
}
func (m *Market) AddRate(currency string, q Quote) { m.rates[currency] = append(m.rates[currency], q) }

// Done sorts the quotes so that, per day, the user's override comes last, then the latest observation (D-39).
func (m *Market) Done() {
	less := func(qs []Quote) func(i, j int) bool {
		return func(i, j int) bool {
			a, b := qs[i], qs[j]
			if !a.Day.Equal(b.Day) {
				return a.Day.Before(b.Day)
			}
			if a.override() != b.override() {
				return b.override()
			}
			return a.ObservedAt.Before(b.ObservedAt)
		}
	}
	for _, qs := range m.prices {
		sort.SliceStable(qs, less(qs))
	}
	for _, qs := range m.rates {
		sort.SliceStable(qs, less(qs))
	}
}

func latest(qs []Quote, day time.Time) *Quote {
	i := sort.Search(len(qs), func(i int) bool { return qs[i].Day.After(day) }) - 1
	if i < 0 {
		return nil
	}
	return &qs[i]
}

// Price is the newest price of a security on or before day.
func (m *Market) Price(securityID string, day time.Time) *Quote {
	return latest(m.prices[securityID], day)
}

// Rate is the newest rate to CAD of a currency on or before day; CAD is 1.
func (m *Market) Rate(currency string, day time.Time) *Quote {
	if currency == "CAD" {
		return &Quote{Day: day, Value: decimal.NewFromInt(1), Source: "par"}
	}
	return latest(m.rates[currency], day)
}

// Security is what valuation needs to know about a security.
type Security struct {
	GIC      bool
	Currency string // trading currency
}

// Value is one account's day (daily_values).
type Value struct {
	AccountID   string
	Date        time.Time
	MarketValue decimal.Decimal // CAD, valued positions only
	Cash        decimal.Decimal // CAD, currencies with a rate only
	Flow        decimal.Decimal // CAD, external flows (+ in, - out)
	Income      decimal.Decimal // CAD
	Fees        decimal.Decimal // CAD (negative: paid)
	Excluded    int             // positions left out of MarketValue
	Flags       []string
}

// Total is MarketValue + Cash, the V_d of the time-weighted return.
func (v Value) Total() decimal.Decimal { return v.MarketValue.Add(v.Cash) }

// Position is one account's open position on a day (daily_positions), with the basis of its value (NFR-2).
type Position struct {
	AccountID     string
	SecurityID    string
	Date          time.Time
	Quantity      decimal.Decimal
	BookCurrency  string
	Cost          *decimal.Decimal
	CostCAD       *decimal.Decimal
	Price         *decimal.Decimal
	PriceCurrency string
	PriceSource   string
	PriceDate     *time.Time
	PriceOverride string
	FXRate        *decimal.Decimal
	FXSource      string
	FXDate        *time.Time
	MarketValue   *decimal.Decimal // CAD; nil when left out (see Flags)
	Flags         []string
}

// Input is everything one computation needs. Txs is the user's whole ledger (every account, so internal transfers
// are complete); rows are emitted for Accounts (nil: all) on the days From..To, each account from its first row.
type Input struct {
	Txs        []calc.Tx
	Securities map[string]Security
	Market     *Market
	Accounts   map[string]bool
	From, To   time.Time
}

// Compute replays the ledger and values every requested account on every day.
func Compute(in Input) ([]Value, []Position) {
	byDay := map[time.Time][]*calc.Tx{}
	first := map[string]time.Time{}
	arrive := arrivals(in.Txs)
	for i := range in.Txs {
		t := &in.Txs[i]
		byDay[flowDay(t, arrive)] = append(byDay[flowDay(t, arrive)], t)
		if f, ok := first[t.AccountID]; !ok || t.TradeDate.Before(f) {
			first[t.AccountID] = t.TradeDate
		}
	}
	if len(in.Txs) == 0 {
		return nil, nil
	}
	start := in.Txs[0].TradeDate
	for _, t := range in.Txs {
		if t.TradeDate.Before(start) {
			start = t.TradeDate
		}
	}

	// The replay's state after each trade date; days without rows keep the previous state.
	states := map[time.Time]calc.Result{}
	opts := calc.Options{RateToCAD: func(cur string, day time.Time) *decimal.Decimal {
		if q := in.Market.Rate(cur, day); q != nil && day.Sub(q.Day) <= staleFXDays*24*time.Hour {
			return &q.Value
		}
		return nil
	}, Close: func(sec string, day time.Time) (*decimal.Decimal, string) {
		if q := in.Market.Price(sec, day); q != nil && day.Sub(q.Day) <= 6*24*time.Hour {
			return &q.Value, q.Currency
		}
		return nil, ""
	}}
	calc.ReplayDays(in.Txs, opts, func(day time.Time, st calc.Result) { states[day] = st })

	e := &engine{in: in, trade: map[string]Quote{}}
	var values []Value
	var positions []Position
	var state calc.Result
	for day := start; !day.After(in.To); day = day.AddDate(0, 0, 1) {
		if st, ok := states[day]; ok {
			state = st
		}
		rows := byDay[day]
		e.noteTrades(day, rows)
		if day.Before(in.From) {
			continue
		}
		accts := map[string]*Value{}
		for acct, f := range first {
			if day.Before(f) || (in.Accounts != nil && !in.Accounts[acct]) {
				continue
			}
			accts[acct] = &Value{AccountID: acct, Date: day}
		}
		for _, p := range state.Positions {
			v := accts[p.AccountID]
			if v == nil || p.Quantity.IsZero() {
				continue
			}
			dp := e.position(p, day)
			positions = append(positions, dp)
			if dp.MarketValue == nil {
				v.Excluded++
			} else {
				v.MarketValue = v.MarketValue.Add(*dp.MarketValue)
			}
			v.Flags = append(v.Flags, dp.Flags...)
		}
		for _, c := range state.Cash {
			v := accts[c.AccountID]
			if v == nil || c.Amount.IsZero() {
				continue
			}
			q := in.Market.Rate(c.Currency, day)
			if q == nil {
				v.Flags = append(v.Flags, FlagFXMissing)
				continue
			}
			if day.Sub(q.Day) > staleFXDays*24*time.Hour {
				v.Flags = append(v.Flags, FlagStaleFX)
			}
			v.Cash = v.Cash.Add(c.Amount.Mul(q.Value))
		}
		for _, t := range rows {
			if v := accts[t.AccountID]; v != nil {
				e.flowsOf(v, t, day)
			}
		}
		ids := make([]string, 0, len(accts))
		for id := range accts {
			ids = append(ids, id)
		}
		sort.Strings(ids)
		for _, id := range ids {
			v := accts[id]
			v.MarketValue, v.Cash = v.MarketValue.Round(valuePlaces), v.Cash.Round(valuePlaces)
			v.Flow, v.Income, v.Fees = v.Flow.Round(valuePlaces), v.Income.Round(valuePlaces), v.Fees.Round(valuePlaces)
			v.Flags = uniq(v.Flags)
			values = append(values, *v)
		}
	}
	return values, positions
}

// arrivals is, per carried group (internal transfer, symbol change, journal), the day its last giving leg ran: the
// replay holds a receiving leg until then, so its flow counts that day too (calculations.md).
func arrivals(txs []calc.Tx) map[string]time.Time {
	out := map[string]time.Time{}
	for _, t := range txs {
		if t.GroupID == "" || t.Counterparty == "" || t.Type != "TRANSFER_OUT" {
			continue
		}
		if d, ok := out[t.GroupID]; !ok || t.TradeDate.After(d) {
			out[t.GroupID] = t.TradeDate
		}
	}
	return out
}

func flowDay(t *calc.Tx, arrive map[string]time.Time) time.Time {
	if t.Type == "TRANSFER_IN" && t.SecurityID != "" && t.Counterparty != "" {
		if d, ok := arrive[t.GroupID]; ok && d.After(t.TradeDate) {
			return d
		}
	}
	return t.TradeDate
}

type engine struct {
	in    Input
	trade map[string]Quote // last trade price per security, for securities without a market price
}

// noteTrades remembers each security's last trade price (BUY, SELL, DRIP price; a transfer's value per share).
func (e *engine) noteTrades(day time.Time, rows []*calc.Tx) {
	for _, t := range rows {
		if t.SecurityID == "" || t.Quantity == nil || t.Quantity.IsZero() {
			continue
		}
		var price *decimal.Decimal
		switch t.Type {
		case "BUY", "SELL", "DRIP":
			price = t.Price
		case "TRANSFER_IN", "TRANSFER_OUT":
			if t.GrossAmount != nil {
				p := t.GrossAmount.Abs().DivRound(t.Quantity.Abs(), 8)
				price = &p
			}
		}
		if price != nil && price.IsPositive() {
			e.trade[t.SecurityID] = Quote{Day: day, Value: *price, Currency: t.Currency, Source: SourceTrade}
		}
	}
}

// price is a security's price on day and the flags it raises; nil when there is none of any kind.
func (e *engine) price(securityID string, day time.Time) (*Quote, []string) {
	if sec, ok := e.in.Securities[securityID]; ok && sec.GIC {
		return &Quote{Day: day, Value: decimal.NewFromInt(1), Currency: sec.Currency, Source: SourcePrincipal}, nil
	}
	if q := e.in.Market.Price(securityID, day); q != nil {
		if day.Sub(q.Day) > staleDays*24*time.Hour {
			return q, []string{FlagStalePrice}
		}
		return q, nil
	}
	if q, ok := e.trade[securityID]; ok {
		return &q, []string{FlagTradePrice}
	}
	return nil, []string{FlagNoValue}
}

// value is the CAD value of qty shares on day, with its price and rate quotes.
func (e *engine) value(securityID string, qty decimal.Decimal, day time.Time) (*decimal.Decimal, *Quote, *Quote, []string) {
	pq, flags := e.price(securityID, day)
	if pq == nil {
		return nil, nil, nil, flags
	}
	rq := e.in.Market.Rate(pq.Currency, day)
	if rq == nil {
		return nil, pq, nil, append(flags, FlagFXMissing)
	}
	if day.Sub(rq.Day) > staleFXDays*24*time.Hour {
		flags = append(flags, FlagStaleFX)
	}
	v := qty.Mul(pq.Value).Mul(rq.Value).Round(valuePlaces)
	return &v, pq, rq, flags
}

func (e *engine) position(p *calc.Position, day time.Time) Position {
	out := Position{AccountID: p.AccountID, SecurityID: p.SecurityID, Date: day, Quantity: p.Quantity,
		BookCurrency: p.BookCurrency, Cost: p.Cost, CostCAD: p.CostCAD}
	for _, f := range p.Flags {
		if f.Code == calc.FlagNegativeHolding {
			out.Flags = []string{FlagMissingHistory}
			return out
		}
	}
	if p.Quantity.IsNegative() {
		out.Flags = []string{FlagMissingHistory}
		return out
	}
	mv, pq, rq, flags := e.value(p.SecurityID, p.Quantity, day)
	out.MarketValue, out.Flags = mv, flags
	if pq != nil {
		d := pq.Day
		out.Price, out.PriceCurrency, out.PriceSource, out.PriceDate, out.PriceOverride = &pq.Value, pq.Currency,
			pq.Source, &d, pq.OverrideID
	}
	if rq != nil && pq != nil && pq.Currency != "CAD" {
		d := rq.Day
		out.FXRate, out.FXSource, out.FXDate = &rq.Value, rq.Source, &d
	}
	return out
}

// rowRate converts a ledger row: its own broker rate, else the rate of its day (D-6).
func (e *engine) rowRate(t *calc.Tx, day time.Time) (*decimal.Decimal, []string) {
	if t.Currency == "CAD" {
		one := decimal.NewFromInt(1)
		return &one, nil
	}
	if t.FXRateToCAD != nil {
		return t.FXRateToCAD, nil
	}
	q := e.in.Market.Rate(t.Currency, day)
	if q == nil {
		return nil, []string{FlagFXMissing}
	}
	if day.Sub(q.Day) > staleFXDays*24*time.Hour {
		return &q.Value, []string{FlagStaleFX}
	}
	return &q.Value, nil
}

func (e *engine) flowsOf(v *Value, t *calc.Tx, day time.Time) {
	cad := func(amount decimal.Decimal) decimal.Decimal {
		r, flags := e.rowRate(t, day)
		v.Flags = append(v.Flags, flags...)
		if r == nil {
			return decimal.Zero
		}
		return amount.Mul(*r)
	}
	switch t.Type {
	case "DEPOSIT", "WITHDRAWAL", "GRANT":
		v.Flow = v.Flow.Add(cad(t.NetAmount))
	case "TRANSFER_IN", "TRANSFER_OUT":
		v.Flow = v.Flow.Add(cad(t.NetAmount))
		if t.SecurityID == "" || t.Quantity == nil || t.Quantity.IsZero() {
			return
		}
		sign := decimal.NewFromInt(1)
		if t.Type == "TRANSFER_OUT" {
			sign = sign.Neg()
		}
		qty := t.Quantity.Abs()
		var amount decimal.Decimal
		switch {
		case t.Counterparty == "" && t.GrossAmount != nil: // the broker's value (D-23)
			amount = cad(t.GrossAmount.Abs())
		default: // the shares' value of the day; both legs of an internal transfer (D-4, D-27)
			mv, _, _, flags := e.value(t.SecurityID, qty, day)
			v.Flags = append(v.Flags, flags...)
			if mv == nil {
				return
			}
			amount = *mv
		}
		v.Flow = v.Flow.Add(sign.Mul(amount))
	case "DIVIDEND", "DISTRIBUTION", "INTEREST", "WITHHOLDING_TAX":
		v.Income = v.Income.Add(cad(t.NetAmount))
	case "FEE":
		v.Fees = v.Fees.Add(cad(t.NetAmount))
	}
}

func uniq(flags []string) []string {
	seen := map[string]bool{}
	out := []string{}
	for _, f := range flags {
		if !seen[f] {
			seen[f] = true
			out = append(out, f)
		}
	}
	sort.Strings(out)
	return out
}
