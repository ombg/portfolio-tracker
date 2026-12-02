package allocation

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/shopspring/decimal"
)

// Golden fixture testdata/synthetic/allocation (D-42), worked by hand in its README.

func fixture(t *testing.T, file string, into any) {
	t.Helper()
	_, f, _, _ := runtime.Caller(0)
	path := filepath.Join(filepath.Dir(f), "..", "..", "..", "..", "testdata", "synthetic", "allocation", file)
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(b, into); err != nil {
		t.Fatalf("%s: %v", path, err)
	}
}

func dec(s *string) *decimal.Decimal {
	if s == nil {
		return nil
	}
	d := decimal.RequireFromString(*s)
	return &d
}

func goldenInput(t *testing.T) Input {
	var raw struct {
		Accounts []struct {
			ID, Name, Type, Broker string
			Managed                bool
		} `json:"accounts"`
		Positions []struct {
			AccountID      string             `json:"account_id"`
			SecurityID     string             `json:"security_id"`
			Label          string             `json:"label"`
			Currency       string             `json:"currency"`
			Value          *string            `json:"value"`
			Classification map[string]*string `json:"classification"`
		} `json:"positions"`
		Cash []struct {
			AccountID string  `json:"account_id"`
			Currency  string  `json:"currency"`
			Amount    string  `json:"amount"`
			Rate      *string `json:"rate"`
		} `json:"cash"`
		Targets map[string][]struct {
			Bucket string `json:"bucket"`
			Pct    string `json:"pct"`
		} `json:"targets"`
	}
	fixture(t, "input.json", &raw)
	var in Input
	for _, a := range raw.Accounts {
		in.Accounts = append(in.Accounts, Account{ID: a.ID, Name: a.Name, Type: a.Type, Broker: a.Broker,
			Managed: a.Managed})
	}
	for _, p := range raw.Positions {
		in.Positions = append(in.Positions, Position{AccountID: p.AccountID, SecurityID: p.SecurityID, Label: p.Label,
			TradingCurrency: p.Currency, Classification: p.Classification, Value: dec(p.Value)})
	}
	for _, c := range raw.Cash {
		in.Cash = append(in.Cash, Cash{AccountID: c.AccountID, Currency: c.Currency,
			Amount: decimal.RequireFromString(c.Amount), Rate: dec(c.Rate)})
	}
	in.Targets = map[string][]Target{}
	for dim, ts := range raw.Targets {
		for _, x := range ts {
			in.Targets[dim] = append(in.Targets[dim], Target{Bucket: x.Bucket, Pct: decimal.RequireFromString(x.Pct)})
		}
	}
	return in
}

type expected struct {
	Total      string `json:"total"`
	Dimensions map[string][]struct {
		Key, Label, Value, Share string
		Lines                    int
		Unclassified             bool
		Target                   *string `json:"target"`
		VarianceShare            *string `json:"variance_share"`
		VarianceValue            *string `json:"variance_value"`
	} `json:"dimensions"`
	Targets map[string]struct {
		SumPct string `json:"sum_pct"`
		Flag   string `json:"flag"`
	} `json:"targets"`
	Concentration struct {
		Largest struct{ Key, Label, Value, Share string } `json:"largest"`
		Top10   string                                    `json:"top10_share"`
		Count   int                                       `json:"count"`
		Top     []string                                  `json:"top"`
	} `json:"concentration"`
	Excluded []struct {
		Kind       string  `json:"kind"`
		AccountID  string  `json:"account_id"`
		SecurityID string  `json:"security_id"`
		Label      string  `json:"label"`
		Reason     string  `json:"reason"`
		Currency   string  `json:"currency"`
		Amount     *string `json:"amount"`
	} `json:"excluded"`
}

func eq(t *testing.T, what string, got decimal.Decimal, want string) {
	t.Helper()
	if !got.Equal(decimal.RequireFromString(want)) {
		t.Errorf("%s = %s, want %s", what, got, want)
	}
}

func TestGolden(t *testing.T) {
	var want expected
	fixture(t, "expected.json", &want)
	rep := Compute(goldenInput(t))

	if rep.Total == nil {
		t.Fatal("total is nil")
	}
	eq(t, "total", *rep.Total, want.Total)
	if len(rep.Dimensions) != len(Dimensions) || len(want.Dimensions) != len(Dimensions) {
		t.Fatalf("%d dimensions, expected file %d, want %d", len(rep.Dimensions), len(want.Dimensions), len(Dimensions))
	}
	for i, d := range rep.Dimensions {
		if d.Key != Dimensions[i] {
			t.Errorf("dimension %d = %s, want %s", i, d.Key, Dimensions[i])
		}
		w := want.Dimensions[d.Key]
		if len(d.Buckets) != len(w) {
			t.Errorf("%s: %d buckets %+v, want %d", d.Key, len(d.Buckets), d.Buckets, len(w))
			continue
		}
		sum := decimal.Zero
		for j, b := range d.Buckets {
			x := w[j]
			if b.Key != x.Key || b.Label != x.Label || b.Lines != x.Lines || b.Unclassified != x.Unclassified {
				t.Errorf("%s[%d] = %s/%s lines %d unclassified %v, want %s/%s %d %v", d.Key, j, b.Key, b.Label,
					b.Lines, b.Unclassified, x.Key, x.Label, x.Lines, x.Unclassified)
			}
			eq(t, d.Key+" "+b.Key+" value", b.Value, x.Value)
			eq(t, d.Key+" "+b.Key+" share", b.Share, x.Share)
			for _, f := range []struct {
				name string
				got  *decimal.Decimal
				want *string
			}{{"target", b.Target, x.Target}, {"variance share", b.VarianceShare, x.VarianceShare},
				{"variance value", b.VarianceValue, x.VarianceValue}} {
				switch {
				case (f.got == nil) != (f.want == nil):
					t.Errorf("%s %s %s = %v, want %v", d.Key, b.Key, f.name, f.got, f.want)
				case f.got != nil:
					eq(t, d.Key+" "+b.Key+" "+f.name, *f.got, *f.want)
				}
			}
			sum = sum.Add(b.Value)
		}
		eq(t, d.Key+" sums to the total", sum, want.Total) // nothing dropped
		wt, has := want.Targets[d.Key]
		switch {
		case has != (d.Targets != nil):
			t.Errorf("%s targets %+v, want %v", d.Key, d.Targets, has)
		case has:
			eq(t, d.Key+" target sum", d.Targets.SumPct, wt.SumPct)
			if d.Targets.Flag != wt.Flag {
				t.Errorf("%s flag %q, want %q", d.Key, d.Targets.Flag, wt.Flag)
			}
		}
	}

	c := rep.Concentration
	if c.Largest == nil || c.Largest.Key != want.Concentration.Largest.Key || c.Count != want.Concentration.Count {
		t.Fatalf("concentration %+v", c)
	}
	eq(t, "largest share", c.Largest.Share, want.Concentration.Largest.Share)
	eq(t, "top 10 share", *c.Top10, want.Concentration.Top10)
	if len(c.Top) != len(want.Concentration.Top) {
		t.Fatalf("top %+v", c.Top)
	}
	for i, h := range c.Top {
		if h.Key != want.Concentration.Top[i] {
			t.Errorf("top[%d] = %s, want %s", i, h.Key, want.Concentration.Top[i])
		}
	}

	if len(rep.Excluded) != len(want.Excluded) {
		t.Fatalf("excluded %+v", rep.Excluded)
	}
	for i, e := range rep.Excluded {
		x := want.Excluded[i]
		if e.Kind != x.Kind || e.AccountID != x.AccountID || e.SecurityID != x.SecurityID || e.Label != x.Label ||
			e.Reason != x.Reason || e.Currency != x.Currency || (e.Amount == nil) != (x.Amount == nil) ||
			(e.Amount != nil && !e.Amount.Equal(*dec(x.Amount))) {
			t.Errorf("excluded[%d] = %+v, want %+v", i, e, x)
		}
	}
}

func TestEmptyAndUnpriced(t *testing.T) {
	rep := Compute(Input{})
	if rep.Total != nil || len(rep.Dimensions) != len(Dimensions) || rep.Concentration.Largest != nil {
		t.Errorf("empty: %+v", rep)
	}
	// Nothing priced: no total, every bucket list empty, the position listed (never a 0 share).
	rep = Compute(Input{Accounts: []Account{{ID: "A", Name: "A", Type: "TFSA", Broker: "B"}},
		Positions: []Position{{AccountID: "A", SecurityID: "S", Label: "S"}}})
	if rep.Total != nil || len(rep.Excluded) != 1 || rep.Excluded[0].Reason != NoPrice ||
		len(rep.Dimensions[0].Buckets) != 0 {
		t.Errorf("unpriced: %+v", rep)
	}
	// A position of an account outside the input is ignored (the caller scopes).
	rep = Compute(Input{Positions: []Position{{AccountID: "X", SecurityID: "S", Value: dec(ptr("1"))}}})
	if rep.Total != nil || len(rep.Excluded) != 0 {
		t.Errorf("out of scope: %+v", rep)
	}
}

func ptr(s string) *string { return &s }
