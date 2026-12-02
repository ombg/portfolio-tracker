// Package quality derives an account's history issues (data-quality.md, D-24, D-44): `history_gap_start` when the
// earliest transaction is more than 31 days after the account's opening date, and `negative_holding` for a
// position the history cannot explain (a sale without a prior buy). Issues are computed on request from the
// ledger, never stored by hand, and never shown as zero or success (NFR-4).
package quality

import (
	"sort"
	"time"

	"github.com/ombg/portfolio-tracker/services/api/internal/calc"
)

const (
	HistoryGapStart = "history_gap_start"
	NegativeHolding = "negative_holding"
	// GapDays: a first transaction more than this many days after opened_on raises history_gap_start (D-24).
	GapDays = 31
)

type Account struct {
	ID       string
	OpenedOn *time.Time
}

// Issue is one condition on an account; Security is set for negative_holding.
type Issue struct {
	Kind      string
	AccountID string
	Security  string
	// history_gap_start: the opening date, the first transaction and the days between. negative_holding: the day
	// the quantity first went below 0 and the quantity now.
	OpenedOn, FirstTransaction, Since *time.Time
	Days                              int
	Quantity                          string
}

// Check returns the issues of the accounts, by account in input order, gap first, then negative holdings by security.
func Check(accounts []Account, txs []calc.Tx) []Issue {
	first := map[string]time.Time{}
	for _, t := range txs {
		if f, ok := first[t.AccountID]; !ok || t.TradeDate.Before(f) {
			first[t.AccountID] = t.TradeDate
		}
	}
	negative := map[string][]Issue{}
	for _, p := range calc.Replay(txs).Positions {
		for _, f := range p.Flags {
			if f.Code == calc.FlagNegativeHolding {
				d := f.Date
				negative[p.AccountID] = append(negative[p.AccountID], Issue{Kind: NegativeHolding, AccountID: p.AccountID,
					Security: p.SecurityID, Since: &d, Quantity: p.Quantity.String()})
				break
			}
		}
	}
	var out []Issue
	for _, a := range accounts {
		if f, ok := first[a.ID]; ok && a.OpenedOn != nil {
			if days := int(f.Sub(*a.OpenedOn).Hours() / 24); days > GapDays {
				opened, ft := *a.OpenedOn, f
				out = append(out, Issue{Kind: HistoryGapStart, AccountID: a.ID, OpenedOn: &opened,
					FirstTransaction: &ft, Days: days})
			}
		}
		n := negative[a.ID]
		sort.Slice(n, func(i, j int) bool { return n[i].Security < n[j].Security })
		out = append(out, n...)
	}
	return out
}
