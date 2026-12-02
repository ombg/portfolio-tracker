// Package reconcile compares a broker snapshot with the ledger replayed to the snapshot's day (FR-4, AC-5, D-11,
// data-quality.md "Reconciliation workflow"): quantity per security and cash per currency, line by line. A
// difference stays a difference until the user accepts it with a note; an acceptance holds for the delta it was
// given at, so a later change of the ledger shows the line as unresolved again (NFR-4).
package reconcile

import (
	"sort"

	"github.com/shopspring/decimal"
)

// Line statuses.
const (
	Matched            = "matched"
	QuantityDifference = "quantity_difference"
	CashDifference     = "cash_difference"
	MissingInLedger    = "missing_in_ledger"
	MissingInSnapshot  = "missing_in_snapshot"
)

// Snapshot is the broker side: quantity per security and cash per currency.
type Snapshot struct {
	Quantities map[string]decimal.Decimal // security id -> quantity
	Cash       map[string]decimal.Decimal // currency -> amount
}

// Ledger is the replayed side at the same day, for the same account.
type Ledger struct {
	Quantities map[string]decimal.Decimal
	Cash       map[string]decimal.Decimal
}

// Tolerances per account (D-11).
type Tolerances struct {
	Quantity decimal.Decimal
	Cash     decimal.Decimal
}

// Acceptance is the user's accepted difference of one line.
type Acceptance struct {
	ID    string
	Delta decimal.Decimal // ledger - snapshot when accepted
	Note  string
}

// Key names a line: a security id, or "cash:" + currency.
func Key(securityID, currency string) string {
	if securityID != "" {
		return securityID
	}
	return "cash:" + currency
}

// Line is one compared line. Delta = ledger - snapshot.
type Line struct {
	SecurityID string // "" for cash
	Currency   string // cash lines
	Snapshot   decimal.Decimal
	InSnapshot bool
	Ledger     decimal.Decimal
	InLedger   bool
	Delta      decimal.Decimal
	Status     string
	// Accepted: an acceptance holds for exactly this delta. Stale: the user accepted another delta.
	Accepted   bool
	Stale      bool
	Acceptance *Acceptance
}

// Resolved reports whether the line needs nothing more: matched, or accepted at its current delta.
func (l Line) Resolved() bool { return l.Status == Matched || l.Accepted }

// Compare returns the lines, securities first (by id), then cash (by currency). A security the ledger holds with a
// zero quantity and the snapshot does not list is no line; a zero cash balance in a currency neither side lists
// either.
func Compare(s Snapshot, l Ledger, tol Tolerances, acc map[string]Acceptance) []Line {
	var out []Line
	secs := map[string]bool{}
	for id := range s.Quantities {
		secs[id] = true
	}
	for id, q := range l.Quantities {
		if !q.IsZero() {
			secs[id] = true
		}
	}
	for _, id := range sorted(secs) {
		sq, inS := s.Quantities[id]
		lq := l.Quantities[id]
		inL := !lq.IsZero()
		ln := Line{SecurityID: id, Snapshot: sq, InSnapshot: inS, Ledger: lq, InLedger: inL, Delta: lq.Sub(sq)}
		switch {
		case ln.Delta.Abs().LessThanOrEqual(tol.Quantity):
			ln.Status = Matched
		case !inL:
			ln.Status = MissingInLedger
		case !inS:
			ln.Status = MissingInSnapshot
		default:
			ln.Status = QuantityDifference
		}
		out = append(out, accept(ln, acc[Key(id, "")]))
	}
	curs := map[string]bool{}
	for c := range s.Cash {
		curs[c] = true
	}
	for c, v := range l.Cash {
		if !v.IsZero() {
			curs[c] = true
		}
	}
	for _, c := range sorted(curs) {
		sc, inS := s.Cash[c]
		lc, inL := l.Cash[c]
		ln := Line{Currency: c, Snapshot: sc, InSnapshot: inS, Ledger: lc, InLedger: inL, Delta: lc.Sub(sc)}
		if ln.Delta.Abs().LessThanOrEqual(tol.Cash) {
			ln.Status = Matched
		} else {
			ln.Status = CashDifference
		}
		out = append(out, accept(ln, acc[Key("", c)]))
	}
	return out
}

func accept(ln Line, a Acceptance) Line {
	if a.ID == "" {
		return ln
	}
	ln.Acceptance = &a
	if ln.Status != Matched {
		ln.Accepted = a.Delta.Equal(ln.Delta)
		ln.Stale = !ln.Accepted
	}
	return ln
}

// Counts summarises lines; Unresolved > 0 means the snapshot is not reconciled (never shown as such, NFR-4).
type Counts struct {
	Matched    int `json:"matched"`
	Accepted   int `json:"accepted"`
	Unresolved int `json:"unresolved"`
}

func Count(lines []Line) Counts {
	var c Counts
	for _, l := range lines {
		switch {
		case l.Status == Matched:
			c.Matched++
		case l.Accepted:
			c.Accepted++
		default:
			c.Unresolved++
		}
	}
	return c
}

func sorted(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
