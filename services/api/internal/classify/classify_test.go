package classify

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// Golden cases testdata/synthetic/classification (D-42), worked by hand.

type golden struct {
	Cases []struct {
		Name  string `json:"name"`
		Input struct {
			Type      *string           `json:"type"`
			Exchange  *string           `json:"exchange"`
			Overrides map[string]string `json:"overrides"`
		} `json:"input"`
		Expected map[string][3]*string `json:"expected"`
	} `json:"cases"`
}

func TestGolden(t *testing.T) {
	_, f, _, _ := runtime.Caller(0)
	path := filepath.Join(filepath.Dir(f), "..", "..", "..", "..", "testdata", "synthetic", "classification",
		"cases.json")
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var g golden
	if err := json.Unmarshal(b, &g); err != nil {
		t.Fatal(err)
	}
	if len(g.Cases) == 0 {
		t.Fatal("no cases")
	}
	for _, c := range g.Cases {
		t.Run(c.Name, func(t *testing.T) {
			in := Input{Type: c.Input.Type, Exchange: c.Input.Exchange, Overrides: map[string]Override{}}
			for field, v := range c.Input.Overrides {
				norm, err := Normalize(field, v)
				if err != nil || norm != v {
					t.Fatalf("override %s=%q: %q, %v", field, v, norm, err)
				}
				in.Overrides[field] = Override{ID: "o-" + field, Value: v}
			}
			got := Of(in)
			if len(c.Expected) != len(Fields) {
				t.Fatalf("expected %d fields, the case has %d", len(Fields), len(c.Expected))
			}
			for _, field := range Fields {
				want, ok := c.Expected[field]
				if !ok {
					t.Fatalf("case lacks %s", field)
				}
				v := got.Get(field)
				if s(v.Value) != s(want[0]) || v.Basis != *want[1] || s(v.WithoutOverride) != s(want[2]) {
					t.Errorf("%s = (%s, %s, %s), want (%s, %s, %s)", field, s(v.Value), v.Basis,
						s(v.WithoutOverride), s(want[0]), *want[1], s(want[2]))
				}
				if (v.OverrideID != nil) != (v.Basis == BasisOverride) {
					t.Errorf("%s: override id %v with basis %s", field, v.OverrideID, v.Basis)
				}
			}
			var missing []string
			for _, field := range Fields {
				if c.Expected[field][0] == nil {
					missing = append(missing, field)
				}
			}
			if strings.Join(got.Missing(), ",") != strings.Join(missing, ",") {
				t.Errorf("missing %v, want %v", got.Missing(), missing)
			}
		})
	}
}

func TestNormalize(t *testing.T) {
	for _, c := range []struct{ field, in, want, err string }{
		{Sector, "information technology", "Information Technology", ""},
		{Sector, " Fixed Income ", "Fixed income", ""},
		{Sector, "Technology", "", "must be one of"},
		{Country, "de", "DE", ""},
		{Country, "DEU", "", "two-letter"},
		{Country, "D1", "", "two-letter"},
		{Region, "GLOBAL", "Global", ""},
		{Type, "gic", "", "must be one of"}, // only the import creates GICs (D-26)
		{Type, "REIT", "reit", ""},
		{MarketCapGroup, "mega", "Mega", ""},
		{AssetClass, "multi-asset", "Multi-asset", ""},
		{Industry, "  Banks ", "Banks", ""},
		{Industry, "   ", "", "1 to 100"},
		{Industry, strings.Repeat("x", 101), "", "1 to 100"},
		{"name", "x", "", "must be one of: type"},
	} {
		got, err := Normalize(c.field, c.in)
		if c.err == "" && (err != nil || got != c.want) {
			t.Errorf("Normalize(%s, %q) = %q, %v; want %q", c.field, c.in, got, err, c.want)
		}
		if c.err != "" && (err == nil || !strings.Contains(err.Error(), c.err)) {
			t.Errorf("Normalize(%s, %q) error %v; want %q", c.field, c.in, err, c.err)
		}
	}
}

func s(p *string) string {
	if p == nil {
		return "<nil>"
	}
	return *p
}
