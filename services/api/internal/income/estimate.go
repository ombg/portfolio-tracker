package income

import (
	"sort"
	"time"

	"github.com/shopspring/decimal"
)

// maxLag is the longest gap from an ex-date to a payment that counts as that dividend's payment.
const maxLag = 45

// estimates are the forward income, yields and upcoming schedule of the open positions in self-directed accounts
// (D-41); every number here is an estimate.
func estimates(in Input, pays []Payment) ([]Estimate, Forward, []Scheduled) {
	ests := []Estimate{}
	sched := []Scheduled{}
	var fwd Forward
	var mv, book *decimal.Decimal
	yearAgo, yearOn := in.Today.AddDate(-1, 0, 0), in.Today.AddDate(1, 0, 0)
	lags := map[string]*int{}
	for _, h := range in.Holdings {
		if in.Accounts[h.AccountID].Managed || !h.Quantity.IsPositive() {
			continue // account-level only (D-14)
		}
		sec := in.Securities[h.SecurityID]
		e := Estimate{AccountID: h.AccountID, SecurityID: h.SecurityID, Quantity: h.Quantity, Currency: h.PriceCurrency}
		if sec.Type == "gic" {
			if sec.GICRate != nil && sec.GICMaturity != nil && sec.GICMaturity.After(in.Today) && h.BookValueCAD != nil {
				f := h.BookValueCAD.Mul(*sec.GICRate)
				e.PaymentsPerYear, e.Currency, e.ForwardIncome, e.ForwardIncomeCAD = 1, "CAD", &f, &f
			} else {
				e.Reason = NoDividendData
			}
		} else {
			evs := append([]Event(nil), in.Events[h.SecurityID]...)
			sort.Slice(evs, func(i, j int) bool { return evs[i].ExDate.Before(evs[j].ExDate) })
			if len(evs) == 0 {
				e.Reason = NoDividendData
			} else {
				estimate(in, h, evs, &e, yearAgo)
			}
			if e.ForwardIncome != nil {
				if _, ok := lags[h.SecurityID]; !ok {
					lags[h.SecurityID] = lag(pays, h.SecurityID, evs)
				}
				latest := evs[len(evs)-1]
				amount := h.Quantity.Mul(latest.Amount)
				for k := 1; ; k++ {
					ex := latest.ExDate.AddDate(0, k*12/e.PaymentsPerYear, 0)
					if ex.After(yearOn) {
						break
					}
					if !ex.After(in.Today) {
						continue
					}
					s := Scheduled{AccountID: h.AccountID, SecurityID: h.SecurityID, ExDate: ex.Format(time.DateOnly),
						Currency: latest.Currency, Amount: amount, AmountCAD: mul(amount, rateNow(in, latest.Currency))}
					if l := lags[h.SecurityID]; l != nil {
						d := ex.AddDate(0, 0, *l).Format(time.DateOnly)
						s.PayDate = &d
					}
					sched = append(sched, s)
				}
			}
		}
		if e.ForwardIncomeCAD != nil {
			e.ForwardYield, e.YieldOnCost = div(e.ForwardIncomeCAD, h.MarketValueCAD), div(e.ForwardIncomeCAD, h.BookValueCAD)
		}
		if e.ForwardIncomeCAD != nil && h.MarketValueCAD != nil && h.BookValueCAD != nil {
			fwd.Income = plus(fwd.Income, *e.ForwardIncomeCAD)
			mv, book = plus(mv, *h.MarketValueCAD), plus(book, *h.BookValueCAD)
		} else {
			fwd.Excluded++
		}
		ests = append(ests, e)
	}
	fwd.Yield, fwd.YieldOnCost = div(fwd.Income, mv), div(fwd.Income, book)
	sort.SliceStable(sched, func(i, j int) bool {
		a, b := sched[i], sched[j]
		if a.ExDate != b.ExDate {
			return a.ExDate < b.ExDate
		}
		if a.SecurityID != b.SecurityID {
			return a.SecurityID < b.SecurityID
		}
		return a.AccountID < b.AccountID
	})
	return ests, fwd, sched
}

// estimate fills one position's estimate from its provider dividends (sorted by ex-date, at least one).
func estimate(in Input, h Holding, evs []Event, e *Estimate, yearAgo time.Time) {
	latest := evs[len(evs)-1]
	ex := latest.ExDate.Format(time.DateOnly)
	e.LatestAmount, e.LatestExDate, e.Currency = &latest.Amount, &ex, latest.Currency

	// Trailing yield: the per-share amounts of the last 12 months over the current price, in one currency.
	if h.Price != nil {
		sum := decimal.Zero
		for _, ev := range evs {
			if ev.ExDate.After(yearAgo) && !ev.ExDate.After(in.Today) {
				sum = sum.Add(ev.Amount)
			}
		}
		price := h.Price
		if h.PriceCurrency != latest.Currency {
			price = div(mul(*h.Price, rateNow(in, h.PriceCurrency)), rateNow(in, latest.Currency))
		}
		e.TrailingYield = div(&sum, price)
	}

	count := 0
	from := latest.ExDate.AddDate(-1, 0, 0)
	for _, ev := range evs {
		if ev.ExDate.After(from) {
			count++
		}
	}
	n := perYear(count)
	e.PaymentsPerYear = n
	if latest.ExDate.Before(in.Today.AddDate(0, 0, -365*3/(2*n))) {
		e.Reason = NoRecentDividends
		return
	}
	f := h.Quantity.Mul(latest.Amount).Mul(decimal.NewFromInt(int64(n)))
	e.ForwardIncome, e.ForwardIncomeCAD = &f, mul(f, rateNow(in, latest.Currency))
	if e.ForwardIncomeCAD == nil {
		e.Reason = FlagFXMissing
	}
}

// perYear rounds a count of ex-dates in a year to 1, 2, 4 or 12 a year; a tie goes to the more frequent.
func perYear(count int) int {
	best := 1
	for _, n := range []int{1, 2, 4, 12} {
		if abs(count-n) <= abs(count-best) {
			best = n
		}
	}
	return best
}

func abs(v int) int {
	if v < 0 {
		return -v
	}
	return v
}

// lag is the median number of days from an ex-date to the user's payment of it (the lower middle of an even
// count); nil when no payment follows an ex-date within maxLag days.
func lag(pays []Payment, securityID string, evs []Event) *int {
	var days []int
	for _, p := range pays {
		if p.SecurityID != securityID || p.Kind == KindAdjustment || p.Kind == KindInterest {
			continue
		}
		var ex *time.Time
		for i := range evs {
			if !evs[i].ExDate.After(p.day) {
				ex = &evs[i].ExDate
			}
		}
		if ex == nil {
			continue
		}
		if d := int(p.day.Sub(*ex).Hours() / 24); d <= maxLag {
			days = append(days, d)
		}
	}
	if len(days) == 0 {
		return nil
	}
	sort.Ints(days)
	m := days[(len(days)-1)/2]
	return &m
}
