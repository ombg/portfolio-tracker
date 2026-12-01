package returns

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/shopspring/decimal"
)

// Golden fixtures testdata/synthetic/twr_flows and xirr (specs/testing.md): hand-computed, tolerance 1e-6.

func fixture(t *testing.T, name, file string, into any) {
	t.Helper()
	_, f, _, _ := runtime.Caller(0)
	path := filepath.Join(filepath.Dir(f), "..", "..", "..", "..", "testdata", "synthetic", name, file)
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(b, into); err != nil {
		t.Fatalf("%s: %v", path, err)
	}
}

func day(t *testing.T, s string) time.Time {
	t.Helper()
	d, err := time.Parse(time.DateOnly, s)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

var tolerance6 = decimal.New(1, -6)

func near(t *testing.T, what string, got *decimal.Decimal, want string) {
	t.Helper()
	if got == nil {
		t.Errorf("%s: not available, want %s", what, want)
		return
	}
	w := decimal.RequireFromString(want)
	if got.Sub(w).Abs().GreaterThan(tolerance6) {
		t.Errorf("%s = %s, want %s", what, got, want)
	}
}

func TestTWRFlowsGolden(t *testing.T) {
	var in struct {
		Cases map[string]struct {
			Today string
			Days  []struct {
				Date, Flow, Value string
				Flags             []string
			}
		}
	}
	fixture(t, "twr_flows", "input/days.json", &in)
	var want struct {
		Short, Long map[string]struct {
			From, To, TWR, MWR string
			Annualised         bool
			Flags              map[string]int
		}
	}
	fixture(t, "twr_flows", "expected/returns.json", &want)
	expected := map[string]map[string]struct {
		From, To, TWR, MWR string
		Annualised         bool
		Flags              map[string]int
	}{"short": want.Short, "long": want.Long}
	for name, c := range in.Cases {
		var days []Day
		for _, d := range c.Days {
			days = append(days, Day{Date: day(t, d.Date), Flow: decimal.RequireFromString(d.Flow),
				Value: decimal.RequireFromString(d.Value), Flags: d.Flags})
		}
		s := NewSeries(days)
		periods := s.Periods(day(t, c.Today))
		if len(periods) != len(expected[name]) {
			t.Errorf("%s: %d periods, want %d", name, len(periods), len(expected[name]))
		}
		for _, p := range periods {
			w, ok := expected[name][p.Key]
			if !ok {
				t.Errorf("%s: unexpected period %s", name, p.Key)
				continue
			}
			label := name + " " + p.Key
			if got := p.From.Format(time.DateOnly) + ".." + p.To.Format(time.DateOnly); got != w.From+".."+w.To {
				t.Errorf("%s: period %s, want %s..%s", label, got, w.From, w.To)
			}
			inception := p.Key == "inception"
			twr := s.TWR(p.From, p.To, inception)
			near(t, label+" twr", twr.Return, w.TWR)
			if twr.Annualised != w.Annualised {
				t.Errorf("%s twr annualised = %v", label, twr.Annualised)
			}
			mwr := s.MWR(p.From, p.To, inception)
			near(t, label+" mwr", mwr.Return, w.MWR)
			if mwr.Annualised != w.Annualised {
				t.Errorf("%s mwr annualised = %v", label, mwr.Annualised)
			}
			got := map[string]int{}
			for _, f := range twr.Quality.Flags {
				got[f.Code] = f.Days
			}
			if len(got) != len(w.Flags) {
				t.Errorf("%s flags = %v, want %v", label, got, w.Flags)
			}
			for code, n := range w.Flags {
				if got[code] != n {
					t.Errorf("%s flag %s: %d days, want %d", label, code, got[code], n)
				}
			}
			if wantStatus := map[bool]string{true: "degraded", false: "ok"}[len(w.Flags) > 0]; twr.Quality.Status != wantStatus {
				t.Errorf("%s quality %s, want %s", label, twr.Quality.Status, wantStatus)
			}
		}
	}
}

func TestXIRRGolden(t *testing.T) {
	var in struct {
		Cases map[string][]struct{ Date, Amount string }
	}
	fixture(t, "xirr", "input/flows.json", &in)
	var raw map[string]json.RawMessage
	fixture(t, "xirr", "expected/xirr.json", &raw)
	want := map[string]struct{ Rate, Reason string }{}
	for k, v := range raw {
		if k == "_comment" {
			continue
		}
		var w struct{ Rate, Reason string }
		if err := json.Unmarshal(v, &w); err != nil {
			t.Fatal(err)
		}
		want[k] = w
	}
	for name, c := range in.Cases {
		var flows []Flow
		for _, f := range c {
			flows = append(flows, Flow{Date: day(t, f.Date), Amount: decimal.RequireFromString(f.Amount)})
		}
		r, reason := XIRR(flows, 365)
		w := want[name]
		if w.Reason != "" {
			if r != nil || reason != w.Reason {
				t.Errorf("%s: got %v %q, want %q", name, r, reason, w.Reason)
			}
			continue
		}
		near(t, name, r, w.Rate)
	}
}

func TestNotAvailable(t *testing.T) {
	d := func(s string) time.Time { return day(t, s) }
	empty := NewSeries([]Day{{Date: d("2025-01-01")}, {Date: d("2025-01-02")}})
	if _, ok := empty.Inception(); ok {
		t.Error("inception without capital")
	}
	if r := empty.TWR(d("2025-01-01"), d("2025-01-02"), false); r.Return != nil || r.Reason != NoCapital {
		t.Errorf("twr without capital: %+v", r)
	}
	if r := empty.MWR(d("2025-01-01"), d("2025-01-02"), false); r.Return != nil || r.Reason != TooFewFlows {
		t.Errorf("mwr without flows: %+v", r)
	}
	// A deposit and its value on the same day: one flow pair on one day, no time to grow.
	same := NewSeries([]Day{{Date: d("2025-01-01"), Flow: decimal.NewFromInt(100), Value: decimal.NewFromInt(100)}})
	if r := same.MWR(d("2025-01-01"), d("2025-01-01"), false); r.Return != nil || r.Reason != TooFewFlows {
		t.Errorf("same-day mwr: %+v", r)
	}
	if r := same.TWR(d("2025-01-01"), d("2025-01-01"), false); r.Return == nil || !r.Return.IsZero() {
		t.Errorf("same-day twr: %+v", r)
	}
}
