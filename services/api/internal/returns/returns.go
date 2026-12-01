// Package returns computes time-weighted and money-weighted returns from a scope's daily values and flows
// (specs/calculations.md, FR-9, D-4, D-5, D-40). It is pure: no database, no clock. Ratios are decimals like money
// (rule 3); a return that cannot be computed is nil with a reason, never 0 (NFR-4, D-5).
package returns

import (
	"sort"
	"time"

	"github.com/shopspring/decimal"
)

// Day is a scope's end-of-day value and the day's external flows (+ in, - out) at the start of the day, both in CAD,
// with the day's flags. Out is what left at the end of the day (a security's sales and income, D-40; 0 for a scope).
// Days are consecutive calendar days in date order.
type Day struct {
	Date  time.Time
	Value decimal.Decimal
	Flow  decimal.Decimal
	Out   decimal.Decimal
	Flags []string
}

// Reasons a return is not available (D-5).
const (
	NoCapital   = "no_capital"    // no day in the period had capital at work
	TooFewFlows = "too_few_flows" // fewer than two cash flows
	OneSign     = "one_sign"      // every cash flow has the same sign
	NoRoot      = "no_root"       // the money-weighted equation has no solution in range
)

// Quality is `ok`, or `degraded` with each flag and the number of days in the period that carry it (D-40).
type Quality struct {
	Status string      `json:"status"`
	Flags  []FlagCount `json:"flags"`
}

type FlagCount struct {
	Code string `json:"code"`
	Days int    `json:"days"`
}

// Result is one return for one period.
type Result struct {
	Return     *decimal.Decimal `json:"return"` // nil: not available, see Reason
	Annualised bool             `json:"annualised"`
	Reason     string           `json:"reason,omitempty"`
	From       string           `json:"from"`
	To         string           `json:"to"`
	Quality    Quality          `json:"data_quality"`
}

const (
	places     = 16 // each factor and product (calculations.md)
	work       = 14 // the money-weighted solver's working precision (rate to 1e-10)
	discPlaces = 24 // discount factors, which get small over long periods
	daysYear   = 365
	maxIter    = 100
	tolerance  = "0.0000000001" // 1e-10 on the rate
)

var (
	one = decimal.NewFromInt(1)
	tol = decimal.RequireFromString(tolerance)
)

// Series indexes days by date for period lookups.
type Series struct {
	days  []Day
	index map[time.Time]int
}

func NewSeries(days []Day) *Series {
	s := &Series{days: days, index: make(map[time.Time]int, len(days))}
	for i, d := range days {
		s.index[d.Date] = i
	}
	return s
}

func (s *Series) Days() []Day { return s.days }

// Inception is the first day with capital at work (a value or a flow), or false when there is none.
func (s *Series) Inception() (time.Time, bool) {
	for _, d := range s.days {
		if !d.Value.IsZero() || !d.Flow.IsZero() || !d.Out.IsZero() {
			return d.Date, true
		}
	}
	return time.Time{}, false
}

// span is the days of [from, to] and the value at the end of the day before from (0 before the series).
func (s *Series) span(from, to time.Time) ([]Day, decimal.Decimal) {
	lo := sort.Search(len(s.days), func(i int) bool { return !s.days[i].Date.Before(from) })
	hi := sort.Search(len(s.days), func(i int) bool { return s.days[i].Date.After(to) })
	prev := decimal.Zero
	if lo > 0 && lo <= len(s.days) {
		prev = s.days[lo-1].Value
	}
	if lo > hi {
		lo = hi
	}
	return s.days[lo:hi], prev
}

func quality(days []Day) Quality {
	count := map[string]int{}
	for _, d := range days {
		seen := map[string]bool{}
		for _, f := range d.Flags {
			if !seen[f] {
				seen[f] = true
				count[f]++
			}
		}
	}
	q := Quality{Status: "ok", Flags: []FlagCount{}}
	for code, n := range count {
		q.Flags = append(q.Flags, FlagCount{Code: code, Days: n})
	}
	sort.Slice(q.Flags, func(i, j int) bool { return q.Flags[i].Code < q.Flags[j].Code })
	if len(q.Flags) > 0 {
		q.Status = "degraded"
	}
	return q
}

func result(from, to time.Time, days []Day) Result {
	return Result{From: from.Format(time.DateOnly), To: to.Format(time.DateOnly), Quality: quality(days)}
}

// TWR is the time-weighted return over [from, to], r_d = (V_d + Out_d) / (V_{d-1} + F_d) - 1; annualise asks for the annual rate when the period is longer than
// 365 days (since inception, D-4).
func (s *Series) TWR(from, to time.Time, annualise bool) Result {
	days, prev := s.span(from, to)
	out := result(from, to, days)
	growth, worked := one, false
	for _, d := range days {
		start := prev.Add(d.Flow)
		prev = d.Value
		if !start.IsPositive() { // no capital at work
			continue
		}
		worked = true
		growth = growth.Mul(d.Value.Add(d.Out).DivRound(start, places)).Round(places)
	}
	if !worked {
		out.Reason = NoCapital
		return out
	}
	r := growth.Sub(one)
	n := int(to.Sub(from).Hours()/24) + 1
	if annualise && n > daysYear && growth.IsPositive() {
		if a, err := growth.PowWithPrecision(decimal.NewFromInt(daysYear).DivRound(decimal.NewFromInt(int64(n)), places),
			places); err == nil {
			r = a.Sub(one)
			out.Annualised = true
		}
	}
	r = r.Round(places)
	out.Return = &r
	return out
}

// Flow is one cash flow from the investor's view (a deposit is negative) on a day.
type Flow struct {
	Date   time.Time
	Amount decimal.Decimal
}

// MWR is the money-weighted return over [from, to] (D-5, D-40). Since inception (annualised) it is the annual rate;
// otherwise the period's own return.
func (s *Series) MWR(from, to time.Time, annualised bool) Result {
	days, prev := s.span(from, to)
	out := result(from, to, days)
	if len(days) == 0 {
		out.Reason = NoCapital
		return out
	}
	var flows []Flow
	if !prev.IsZero() {
		flows = append(flows, Flow{Date: days[0].Date, Amount: prev.Neg()})
	}
	for _, d := range days {
		if !d.Flow.IsZero() {
			flows = append(flows, Flow{Date: d.Date, Amount: d.Flow.Neg()})
		}
		if !d.Out.IsZero() {
			flows = append(flows, Flow{Date: d.Date, Amount: d.Out})
		}
	}
	last := days[len(days)-1]
	if !last.Value.IsZero() {
		flows = append(flows, Flow{Date: last.Date, Amount: last.Value})
	}
	if len(flows) < 2 {
		out.Reason = TooFewFlows
		return out
	}
	// Since inception and longer than a year: the annual rate. Otherwise the period's own return, with the times
	// as fractions of the period (D-40).
	// The period runs from the first cash flow to the last (a position closed early ends with its sale).
	span := int64(flows[len(flows)-1].Date.Sub(flows[0].Date).Hours() / 24)
	unit := int64(daysYear)
	if !annualised || span <= daysYear {
		unit, annualised = span, false
	}
	r, reason := XIRR(flows, unit)
	if r == nil {
		out.Reason = reason
		return out
	}
	out.Annualised = annualised
	out.Return = r
	return out
}

// XIRR solves sum CF_i / (1 + r)^((d_i - d_0) / unit) = 0 (calculations.md; unit 365 gives the annual rate):
// Newton-Raphson from 0.1, bisection on [-0.9999, 10] when Newton leaves the range or does not converge. Flows on
// one day are summed first.
func XIRR(flows []Flow, unit int64) (*decimal.Decimal, string) {
	byDay := map[time.Time]decimal.Decimal{}
	for _, f := range flows {
		byDay[f.Date] = byDay[f.Date].Add(f.Amount)
	}
	var cf []Flow
	for d, a := range byDay {
		if !a.IsZero() {
			cf = append(cf, Flow{Date: d, Amount: a})
		}
	}
	if len(cf) < 2 || unit <= 0 {
		return nil, TooFewFlows
	}
	sort.Slice(cf, func(i, j int) bool { return cf[i].Date.Before(cf[j].Date) })
	pos, neg := false, false
	for _, f := range cf {
		pos = pos || f.Amount.IsPositive()
		neg = neg || f.Amount.IsNegative()
	}
	if !pos || !neg {
		return nil, OneSign
	}
	t := make([]int64, len(cf)) // days since the first flow
	for i, f := range cf {
		t[i] = int64(f.Date.Sub(cf[0].Date).Hours() / 24)
	}
	lo, hi := decimal.RequireFromString("-0.9999"), decimal.NewFromInt(10)
	if r, ok := newton(cf, t, unit, lo, hi); ok {
		return &r, ""
	}
	if r, ok := bisect(cf, t, unit, lo, hi); ok {
		return &r, ""
	}
	return nil, NoRoot
}

// npv is f(r) and f'(r). With q = (1 + r)^(-1/unit), one exponential per call, flow i is discounted by q^t_i; the
// powers are built from the previous flow's (flows are in date order).
func npv(cf []Flow, t []int64, unit int64, r decimal.Decimal) (decimal.Decimal, decimal.Decimal, bool) {
	base := one.Add(r)
	ln, err := base.Ln(work)
	if err != nil {
		return decimal.Zero, decimal.Zero, false
	}
	q, err := ln.Neg().DivRound(decimal.NewFromInt(unit), discPlaces).ExpTaylor(discPlaces)
	if err != nil {
		return decimal.Zero, decimal.Zero, false
	}
	u := decimal.NewFromInt(unit)
	f, df, disc, at := decimal.Zero, decimal.Zero, one, int64(0)
	for i, c := range cf {
		disc = disc.Mul(pow(q, t[i]-at)).Round(discPlaces)
		at = t[i]
		term := c.Amount.Mul(disc).Round(work)
		f = f.Add(term)
		// d/dr of CF (1 + r)^(-t/unit) = -(t/unit) CF (1 + r)^(-t/unit) / (1 + r)
		df = df.Sub(decimal.NewFromInt(t[i]).Mul(term).DivRound(u.Mul(base), work))
	}
	return f, df, true
}

// pow is q^n by squaring, rounded at each step.
func pow(q decimal.Decimal, n int64) decimal.Decimal {
	out := one
	for n > 0 {
		if n&1 == 1 {
			out = out.Mul(q).Round(discPlaces)
		}
		q = q.Mul(q).Round(discPlaces)
		n >>= 1
	}
	return out
}

func newton(cf []Flow, t []int64, unit int64, lo, hi decimal.Decimal) (decimal.Decimal, bool) {
	r := decimal.RequireFromString("0.1")
	for i := 0; i < maxIter; i++ {
		f, df, ok := npv(cf, t, unit, r)
		if !ok || df.IsZero() {
			return decimal.Zero, false
		}
		next := r.Sub(f.DivRound(df, work))
		if next.LessThanOrEqual(lo) || next.GreaterThan(hi) {
			return decimal.Zero, false
		}
		if next.Sub(r).Abs().LessThan(tol) {
			return next.Round(places), true
		}
		r = next
	}
	return decimal.Zero, false
}

func bisect(cf []Flow, t []int64, unit int64, lo, hi decimal.Decimal) (decimal.Decimal, bool) {
	flo, _, ok1 := npv(cf, t, unit, lo)
	fhi, _, ok2 := npv(cf, t, unit, hi)
	if !ok1 || !ok2 || flo.Sign()*fhi.Sign() > 0 {
		return decimal.Zero, false
	}
	two := decimal.NewFromInt(2)
	for i := 0; i < 200 && hi.Sub(lo).GreaterThan(tol); i++ {
		mid := lo.Add(hi).DivRound(two, work)
		fm, _, ok := npv(cf, t, unit, mid)
		if !ok {
			return decimal.Zero, false
		}
		if fm.Sign() == flo.Sign() {
			lo, flo = mid, fm
		} else {
			hi = mid
		}
	}
	return lo.Add(hi).DivRound(two, places).Round(places), true
}

// Period is a reporting period (D-4): YTD, a completed calendar year, or since inception.
type Period struct {
	Key  string    `json:"key"` // ytd | inception | the year, e.g. "2024"
	From time.Time `json:"-"`
	To   time.Time `json:"-"`
}

// Periods are YTD, every completed calendar year with capital (newest first) and since inception, up to today.
func (s *Series) Periods(today time.Time) []Period {
	start, ok := s.Inception()
	if !ok {
		return nil
	}
	jan1 := time.Date(today.Year(), 1, 1, 0, 0, 0, 0, time.UTC)
	ytd := jan1
	if start.After(ytd) {
		ytd = start
	}
	out := []Period{{Key: "ytd", From: ytd, To: today}}
	for y := today.Year() - 1; y >= start.Year(); y-- {
		from := time.Date(y, 1, 1, 0, 0, 0, 0, time.UTC)
		if start.After(from) {
			from = start
		}
		out = append(out, Period{Key: itoa(y), From: from, To: time.Date(y, 12, 31, 0, 0, 0, 0, time.UTC)})
	}
	return append(out, Period{Key: "inception", From: start, To: today})
}

func itoa(y int) string { return decimal.NewFromInt(int64(y)).String() }
