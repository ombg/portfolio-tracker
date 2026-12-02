package reconcile

import (
	"testing"

	"github.com/shopspring/decimal"
)

// Worked by hand (data-quality.md, Reconciliation workflow; D-11 tolerances).

func d(s string) decimal.Decimal { return decimal.RequireFromString(s) }

func TestCompare(t *testing.T) {
	snap := Snapshot{
		Quantities: map[string]decimal.Decimal{"A": d("100"), "B": d("10"), "C": d("5"), "E": d("2.00005")},
		Cash:       map[string]decimal.Decimal{"CAD": d("1234.56"), "USD": d("10.50")},
	}
	ledger := Ledger{
		Quantities: map[string]decimal.Decimal{"A": d("100"), "B": d("8"), "D": d("3"), "E": d("2"), "Z": d("0")},
		Cash:       map[string]decimal.Decimal{"CAD": d("1234.565"), "USD": d("0"), "EUR": d("0")},
	}
	tol := Tolerances{Quantity: d("0.0001"), Cash: d("0.01")}
	acc := map[string]Acceptance{
		"B":        {ID: "a1", Delta: d("-2"), Note: "shares in transit"}, // holds: same delta
		"cash:USD": {ID: "a2", Delta: d("-10"), Note: "old"},              // stale: delta is now -10.50
		"A":        {ID: "a3", Delta: d("1"), Note: "was off once"},       // matched now: shown, no effect
	}
	got := Compare(snap, ledger, tol, acc)
	type row struct {
		key, status, delta string
		accepted, stale    bool
	}
	want := []row{
		{"A", Matched, "0", false, false},
		{"B", QuantityDifference, "-2", true, false},
		{"C", MissingInLedger, "-5", false, false},
		{"D", MissingInSnapshot, "3", false, false},
		{"E", Matched, "-0.00005", false, false}, // within 0.0001
		{"cash:CAD", Matched, "0.005", false, false},
		{"cash:USD", CashDifference, "-10.5", false, true},
	}
	if len(got) != len(want) {
		t.Fatalf("%d lines, want %d: %+v", len(got), len(want), got)
	}
	for i, w := range want {
		g := got[i]
		k := Key(g.SecurityID, g.Currency)
		if k != w.key || g.Status != w.status || g.Delta.String() != w.delta || g.Accepted != w.accepted || g.Stale != w.stale {
			t.Errorf("line %d = %s %s %s accepted=%v stale=%v, want %+v", i, k, g.Status, g.Delta, g.Accepted, g.Stale, w)
		}
	}
	if c := Count(got); c != (Counts{Matched: 3, Accepted: 1, Unresolved: 3}) {
		t.Errorf("counts %+v", c)
	}
	if got[0].Acceptance == nil || got[0].Accepted {
		t.Error("an acceptance of a matched line is shown but changes nothing")
	}
}

func TestEmptySidesAreReconciled(t *testing.T) {
	got := Compare(Snapshot{}, Ledger{Cash: map[string]decimal.Decimal{"CAD": d("0")}}, Tolerances{}, nil)
	if len(got) != 0 || Count(got).Unresolved != 0 {
		t.Errorf("%+v", got)
	}
}
