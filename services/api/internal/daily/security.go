package daily

import (
	"sort"
	"time"

	"github.com/shopspring/decimal"

	"github.com/ombg/portfolio-tracker/services/api/internal/calc"
)

// SecurityFlow is what went into one account's position in a security on a day (In: buys at cost with commission,
// transfers and symbol changes in, at the start of the day) and what came out (Out: sales net of commission,
// transfers and symbol changes out, income net of withholding, return of capital, at its end), in CAD (D-4, D-40).
// Counterparty is the other account of an internal transfer, so a combined line can leave those legs out.
type SecurityFlow struct {
	AccountID    string
	Date         time.Time
	In, Out      decimal.Decimal
	Counterparty string
	Flags        []string
}

// SecurityFlows lists the flows of one security's positions from the ledger, with the same rates and values as the
// daily values (a row's broker rate, else the rate of its day; shares moved in kind at the day's value, or the
// broker's value from an untracked account).
func SecurityFlows(in Input, securityID string) []SecurityFlow {
	e := &engine{in: in, trade: map[string]Quote{}}
	arrive := arrivals(in.Txs)
	byDay := map[time.Time][]int{}
	var days []time.Time
	for i := range in.Txs {
		d := in.Txs[i].TradeDate
		if _, ok := byDay[d]; !ok {
			days = append(days, d)
		}
		byDay[d] = append(byDay[d], i)
	}
	sort.Slice(days, func(i, j int) bool { return days[i].Before(days[j]) })
	var out []SecurityFlow
	for _, d := range days {
		rows := make([]*calc.Tx, 0, len(byDay[d]))
		for _, i := range byDay[d] {
			rows = append(rows, &in.Txs[i])
		}
		e.noteTrades(d, rows) // trade prices for securities without a market price, as in Compute
		for _, t := range rows {
			if t.SecurityID != securityID {
				continue
			}
			day := flowDay(t, arrive)
			f := SecurityFlow{AccountID: t.AccountID, Date: day, Counterparty: t.Counterparty}
			cad := func(amount decimal.Decimal) decimal.Decimal {
				r, flags := e.rowRate(t, day)
				f.Flags = append(f.Flags, flags...)
				if r == nil {
					return decimal.Zero
				}
				return amount.Mul(*r)
			}
			qty := decimal.Zero
			if t.Quantity != nil {
				qty = t.Quantity.Abs()
			}
			shares := func() decimal.Decimal { // the day's value of the shares moved
				mv, _, _, flags := e.value(t.SecurityID, qty, day)
				f.Flags = append(f.Flags, flags...)
				if mv == nil {
					return decimal.Zero
				}
				return *mv
			}
			switch t.Type {
			case "BUY", "DRIP":
				if t.Price != nil {
					f.In = cad(qty.Mul(*t.Price).Add(t.Commission))
				} else {
					f.In = cad(t.NetAmount.Neg())
				}
			case "SELL":
				if t.Price != nil {
					f.Out = cad(qty.Mul(*t.Price).Sub(t.Commission))
				} else {
					f.Out = cad(t.NetAmount)
				}
			case "TRANSFER_IN":
				if t.Counterparty == "" && t.GrossAmount != nil {
					f.In = cad(t.GrossAmount.Abs())
				} else {
					f.In = shares()
				}
			case "TRANSFER_OUT":
				if t.Counterparty == "" && t.GrossAmount != nil {
					f.Out = cad(t.GrossAmount.Abs())
				} else {
					f.Out = shares()
				}
			case "SYMBOL_CHANGE", "JOURNAL":
				if t.Quantity == nil || t.Quantity.IsZero() {
					continue
				}
				if t.Quantity.IsNegative() {
					f.Out = shares()
				} else {
					f.In = shares()
				}
			case "DIVIDEND", "DISTRIBUTION", "INTEREST", "WITHHOLDING_TAX", "RETURN_OF_CAPITAL":
				f.Out = cad(t.NetAmount)
			default:
				continue
			}
			f.In, f.Out = f.In.Round(valuePlaces), f.Out.Round(valuePlaces)
			f.Flags = uniq(f.Flags)
			out = append(out, f)
		}
	}
	return out
}
