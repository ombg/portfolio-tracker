// Package income derives paid income and the income estimates (FR-10, D-41, calculations.md "Income") from ledger
// rows, the current holdings and the provider's per-share dividends. It is pure: the caller loads the rows of one
// scope and supplies the rates. Amounts nobody knows (no FX rate) are null and counted, never 0 (NFR-4).
package income

import (
	"sort"
	"strconv"
	"time"

	"github.com/shopspring/decimal"
)

// Kinds of a payment.
const (
	KindDividend     = "dividend"
	KindDistribution = "distribution"
	KindInterest     = "interest"
	KindAdjustment   = "withholding_adjustment" // a tax row linked to no dividend (unlinked tax, a rebate)
)

// Reasons an open position has no estimate.
const (
	NoRecentDividends = "no_recent_dividends"
	NoDividendData    = "no_dividend_data"
	NoPrice           = "no_price"
	FlagFXMissing     = "fx_missing"
)

// Row is one effective ledger row (v_ledger).
type Row struct {
	ID          string
	AccountID   string
	Type        string
	Date        time.Time
	SecurityID  string // "" when none
	Quantity    *decimal.Decimal
	Price       *decimal.Decimal
	Commission  decimal.Decimal
	GrossAmount *decimal.Decimal
	NetAmount   decimal.Decimal
	Currency    string
	FXRateToCAD *decimal.Decimal
	GroupID     string
	RelatedID   string
	Withholding *decimal.Decimal // withholding_tax: the tax rows attributed to a dividend (negative), D-37
}

type Account struct {
	ID      string
	Name    string
	Managed bool
}

type Security struct {
	ID          string
	Type        string // stock, etf, fund, reit, cash_equivalent, gic; "" unknown
	GICIssuer   string
	GICRate     *decimal.Decimal
	GICMaturity *time.Time
}

// Holding is one open position as the replay gives it.
type Holding struct {
	AccountID      string
	SecurityID     string
	Quantity       decimal.Decimal
	BookValueCAD   *decimal.Decimal
	MarketValueCAD *decimal.Decimal
	Price          *decimal.Decimal // current, in PriceCurrency
	PriceCurrency  string
}

// Event is one provider dividend: per share as held on the ex-date.
type Event struct {
	ExDate   time.Time
	Amount   decimal.Decimal
	Currency string
}

type Input struct {
	Today      time.Time
	Rows       []Row // the scope's rows, in ledger order
	Accounts   map[string]Account
	Securities map[string]Security
	Holdings   []Holding
	Events     map[string][]Event // per security, any order
	// RateToCAD is the Bank of Canada rate of a day (previous business day when none); nil when unknown.
	RateToCAD func(currency string, day time.Time) *decimal.Decimal
	// RateNow is the current rate to CAD; nil when unknown.
	RateNow func(currency string) *decimal.Decimal
}

// Payment is one paid amount; native amounts in Currency, CAD amounts null without a rate.
type Payment struct {
	ID             string           `json:"id"`
	AccountID      string           `json:"account_id"`
	SecurityID     string           `json:"security_id,omitempty"`
	Kind           string           `json:"kind"`
	Date           string           `json:"date"`
	Currency       string           `json:"currency"`
	Gross          decimal.Decimal  `json:"gross"`
	Withholding    decimal.Decimal  `json:"withholding"`
	Net            decimal.Decimal  `json:"net"`
	GrossCAD       *decimal.Decimal `json:"gross_cad"`
	WithholdingCAD *decimal.Decimal `json:"withholding_cad"`
	NetCAD         *decimal.Decimal `json:"net_cad"`
	DripShares     *decimal.Decimal `json:"drip_shares"`
	DripAmount     *decimal.Decimal `json:"drip_amount"`
	Flags          []string         `json:"flags"`
	day            time.Time
}

// Amounts are CAD sums; null when every payment counted is unknown. Excluded = payments left out (no rate).
type Amounts struct {
	Gross       *decimal.Decimal `json:"gross"`
	Withholding *decimal.Decimal `json:"withholding"`
	Net         *decimal.Decimal `json:"net"`
	Payments    int              `json:"payments"`
	Excluded    int              `json:"excluded"`
}

func (a *Amounts) add(p *Payment) {
	a.Payments++
	if p.NetCAD == nil {
		a.Excluded++
		return
	}
	a.Gross, a.Withholding, a.Net = plus(a.Gross, *p.GrossCAD), plus(a.Withholding, *p.WithholdingCAD),
		plus(a.Net, *p.NetCAD)
}

// Native sums one currency's payments in that currency.
type Native struct {
	Gross       decimal.Decimal `json:"gross"`
	Withholding decimal.Decimal `json:"withholding"`
	Net         decimal.Decimal `json:"net"`
}

type Group struct {
	Key string `json:"key"`
	Amounts
	Native *Native `json:"native,omitempty"` // currency groups only
}

// SecurityIncome is one line of income by security: a security, a managed account ("account:<id>", D-14) or
// cash interest without a security ("interest").
type SecurityIncome struct {
	Key        string           `json:"key"`
	SecurityID string           `json:"security_id,omitempty"`
	AccountID  string           `json:"account_id,omitempty"`
	All        Amounts          `json:"all"`
	Trailing   Amounts          `json:"trailing_12m"`
	Share      *decimal.Decimal `json:"share"` // of trailing-12-month net income
}

type ReturnOfCapital struct {
	ID         string           `json:"id"`
	AccountID  string           `json:"account_id"`
	SecurityID string           `json:"security_id"`
	Date       string           `json:"date"`
	Currency   string           `json:"currency"`
	Amount     decimal.Decimal  `json:"amount"`
	AmountCAD  *decimal.Decimal `json:"amount_cad"`
}

// Estimate is one open position's forward income (labelled "estimate").
type Estimate struct {
	AccountID        string           `json:"account_id"`
	SecurityID       string           `json:"security_id"`
	Quantity         decimal.Decimal  `json:"quantity"`
	PaymentsPerYear  int              `json:"payments_per_year"`
	LatestAmount     *decimal.Decimal `json:"latest_amount"`
	LatestExDate     *string          `json:"latest_ex_date"`
	Currency         string           `json:"currency"`
	ForwardIncome    *decimal.Decimal `json:"forward_income"` // in Currency
	ForwardIncomeCAD *decimal.Decimal `json:"forward_income_cad"`
	ForwardYield     *decimal.Decimal `json:"forward_yield"`
	TrailingYield    *decimal.Decimal `json:"trailing_yield"`
	YieldOnCost      *decimal.Decimal `json:"yield_on_cost"`
	Reason           string           `json:"reason,omitempty"` // why there is no estimate
}

type Forward struct {
	Income      *decimal.Decimal `json:"income"` // CAD
	Yield       *decimal.Decimal `json:"yield"`
	YieldOnCost *decimal.Decimal `json:"yield_on_cost"`
	Excluded    int              `json:"excluded"` // open positions without an estimate
}

// Scheduled is one estimated upcoming payment.
type Scheduled struct {
	AccountID  string           `json:"account_id"`
	SecurityID string           `json:"security_id"`
	ExDate     string           `json:"ex_date"`
	PayDate    *string          `json:"pay_date"` // null: no lag known
	Currency   string           `json:"currency"`
	Amount     decimal.Decimal  `json:"amount"`
	AmountCAD  *decimal.Decimal `json:"amount_cad"`
}

type Report struct {
	Payments        []Payment         `json:"payments"`
	ReturnOfCapital []ReturnOfCapital `json:"return_of_capital"`
	Total           Amounts           `json:"total"`
	Trailing        Amounts           `json:"trailing_12m"`
	ByMonth         []Group           `json:"by_month"`
	ByQuarter       []Group           `json:"by_quarter"`
	ByYear          []Group           `json:"by_year"`
	ByAccount       []Group           `json:"by_account"`
	ByCurrency      []Group           `json:"by_currency"`
	BySecurity      []SecurityIncome  `json:"by_security"`
	Estimates       []Estimate        `json:"estimates"`
	Forward         Forward           `json:"forward"`
	Schedule        []Scheduled       `json:"schedule"`
}

// Compute builds the report.
func Compute(in Input) Report {
	pays, roc := payments(in)
	rep := Report{Payments: pays, ReturnOfCapital: roc}
	since := in.Today.AddDate(-1, 0, 0) // trailing: after this day, up to today
	groups := map[string]map[string]*Group{}
	group := func(dim, key string) *Group {
		if groups[dim] == nil {
			groups[dim] = map[string]*Group{}
		}
		if groups[dim][key] == nil {
			groups[dim][key] = &Group{Key: key}
		}
		return groups[dim][key]
	}
	secs := map[string]*SecurityIncome{}
	for i := range pays {
		p := &pays[i]
		trailing := p.day.After(since) && !p.day.After(in.Today)
		rep.Total.add(p)
		if trailing {
			rep.Trailing.add(p)
		}
		group("month", p.Date[:7]).add(p)
		group("quarter", p.Date[:4]+"-Q"+strconv.Itoa((int(p.day.Month())+2)/3)).add(p)
		group("year", p.Date[:4]).add(p)
		group("account", p.AccountID).add(p)
		g := group("currency", p.Currency)
		g.add(p)
		if g.Native == nil {
			g.Native = &Native{}
		}
		g.Native.Gross, g.Native.Withholding, g.Native.Net = g.Native.Gross.Add(p.Gross),
			g.Native.Withholding.Add(p.Withholding), g.Native.Net.Add(p.Net)

		key, s := securityKey(in, p)
		if secs[key] == nil {
			secs[key] = &SecurityIncome{Key: key, SecurityID: s.SecurityID, AccountID: s.AccountID}
		}
		secs[key].All.add(p)
		if trailing {
			secs[key].Trailing.add(p)
		}
	}
	rep.ByMonth, rep.ByQuarter, rep.ByYear = sorted(groups["month"]), sorted(groups["quarter"]), sorted(groups["year"])
	rep.ByAccount, rep.ByCurrency = sorted(groups["account"]), sorted(groups["currency"])

	rep.BySecurity = []SecurityIncome{}
	for _, s := range secs {
		if s.Trailing.Net != nil && rep.Trailing.Net != nil && !rep.Trailing.Net.IsZero() {
			sh := s.Trailing.Net.Div(*rep.Trailing.Net)
			s.Share = &sh
		}
		rep.BySecurity = append(rep.BySecurity, *s)
	}
	sort.SliceStable(rep.BySecurity, func(i, j int) bool {
		a, b := rep.BySecurity[i].Trailing.Net, rep.BySecurity[j].Trailing.Net
		switch {
		case a != nil && b != nil && !a.Equal(*b):
			return a.GreaterThan(*b)
		case (a == nil) != (b == nil):
			return a != nil
		}
		return rep.BySecurity[i].Key < rep.BySecurity[j].Key
	})

	rep.Estimates, rep.Forward, rep.Schedule = estimates(in, pays)
	return rep
}

type secRef struct{ SecurityID, AccountID string }

func securityKey(in Input, p *Payment) (string, secRef) {
	if in.Accounts[p.AccountID].Managed {
		return "account:" + p.AccountID, secRef{AccountID: p.AccountID}
	}
	if p.SecurityID == "" {
		return "interest", secRef{}
	}
	return p.SecurityID, secRef{SecurityID: p.SecurityID}
}

func sorted(m map[string]*Group) []Group {
	out := make([]Group, 0, len(m))
	for _, g := range m {
		out = append(out, *g)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Key < out[j].Key })
	return out
}

// payments turns income rows into payments (calculations.md, Income).
func payments(in Input) ([]Payment, []ReturnOfCapital) {
	drips := map[string]*Row{}
	for i := range in.Rows {
		if r := &in.Rows[i]; r.Type == "DRIP" && r.GroupID != "" {
			drips[r.GroupID] = r
		}
	}
	pays := []Payment{}
	roc := []ReturnOfCapital{}
	for i := range in.Rows {
		r := &in.Rows[i]
		var p Payment
		switch r.Type {
		case "DIVIDEND", "DISTRIBUTION", "INTEREST":
			gross := r.NetAmount
			if r.GrossAmount != nil {
				gross = *r.GrossAmount
			}
			wht := gross.Sub(r.NetAmount)
			if r.Withholding != nil {
				wht = wht.Sub(*r.Withholding)
			}
			p = Payment{Kind: kind(in, r), Gross: gross, Withholding: wht, Net: gross.Sub(wht)}
			if d := drips[r.GroupID]; r.Type != "INTEREST" && r.GroupID != "" && d != nil && d.Quantity != nil {
				q := d.Quantity.Abs()
				p.DripShares = &q
				if d.Price != nil {
					amt := q.Mul(*d.Price).Add(d.Commission)
					p.DripAmount = &amt
				}
			}
		case "WITHHOLDING_TAX":
			if r.RelatedID != "" {
				continue // attributed to its dividend (withholding_tax)
			}
			p = Payment{Kind: KindAdjustment, Withholding: r.NetAmount.Neg(), Net: r.NetAmount}
		case "RETURN_OF_CAPITAL":
			amt := r.NetAmount.Abs()
			roc = append(roc, ReturnOfCapital{ID: r.ID, AccountID: r.AccountID, SecurityID: r.SecurityID,
				Date: r.Date.Format(time.DateOnly), Currency: r.Currency, Amount: amt, AmountCAD: mul(amt, rate(in, r))})
			continue
		default:
			continue
		}
		p.ID, p.AccountID, p.SecurityID, p.Currency, p.day = r.ID, r.AccountID, r.SecurityID, r.Currency, r.Date
		p.Date, p.Flags = r.Date.Format(time.DateOnly), []string{}
		if fx := rate(in, r); fx != nil {
			p.GrossCAD, p.WithholdingCAD, p.NetCAD = mul(p.Gross, fx), mul(p.Withholding, fx), mul(p.Net, fx)
		} else {
			p.Flags = append(p.Flags, FlagFXMissing)
		}
		pays = append(pays, p)
	}
	return pays, roc
}

func kind(in Input, r *Row) string {
	switch {
	case r.Type == "INTEREST":
		return KindInterest
	case r.Type == "DISTRIBUTION":
		return KindDistribution
	}
	switch in.Securities[r.SecurityID].Type {
	case "etf", "fund", "reit":
		return KindDistribution
	}
	return KindDividend
}

// rate converts a row: CAD is 1, else its broker rate, else the Bank of Canada rate of its date (D-6).
func rate(in Input, r *Row) *decimal.Decimal {
	if r.Currency == "CAD" {
		one := decimal.NewFromInt(1)
		return &one
	}
	if r.FXRateToCAD != nil {
		return r.FXRateToCAD
	}
	if in.RateToCAD != nil {
		return in.RateToCAD(r.Currency, r.Date)
	}
	return nil
}

func rateNow(in Input, currency string) *decimal.Decimal {
	if currency == "CAD" {
		one := decimal.NewFromInt(1)
		return &one
	}
	if in.RateNow != nil {
		return in.RateNow(currency)
	}
	return nil
}

func plus(a *decimal.Decimal, b decimal.Decimal) *decimal.Decimal {
	if a == nil {
		return &b
	}
	s := a.Add(b)
	return &s
}

func mul(a decimal.Decimal, b *decimal.Decimal) *decimal.Decimal {
	if b == nil {
		return nil
	}
	v := a.Mul(*b)
	return &v
}

func div(a, b *decimal.Decimal) *decimal.Decimal {
	if a == nil || b == nil || b.IsZero() {
		return nil
	}
	v := a.Div(*b)
	return &v
}
