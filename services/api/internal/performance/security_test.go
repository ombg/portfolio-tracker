package performance

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/shopspring/decimal"

	"github.com/ombg/portfolio-tracker/services/api/internal/calc"
	"github.com/ombg/portfolio-tracker/services/api/internal/daily"
)

// Golden fixture testdata/synthetic/security_returns (specs/testing.md): per-security returns, worked by hand.

func fixture(t *testing.T, file string, into any) {
	t.Helper()
	_, f, _, _ := runtime.Caller(0)
	b, err := os.ReadFile(filepath.Join(filepath.Dir(f), "..", "..", "..", "..", "testdata", "synthetic",
		"security_returns", file))
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(b, into); err != nil {
		t.Fatal(err)
	}
}

func TestSecurityReturnsGolden(t *testing.T) {
	var in struct {
		Today        string
		Transactions []map[string]*string
		Closes       []struct{ Date, Price string }
	}
	fixture(t, "input/ledger.json", &in)
	day := func(s string) time.Time { d, _ := time.Parse(time.DateOnly, s); return d }
	dec := func(s *string) *decimal.Decimal {
		if s == nil {
			return nil
		}
		d := decimal.RequireFromString(*s)
		return &d
	}
	var txs []calc.Tx
	for _, m := range in.Transactions {
		get := func(k string) string {
			if v := m[k]; v != nil {
				return *v
			}
			return ""
		}
		tx := calc.Tx{ID: get("id"), AccountID: get("account"), Type: get("type"), TradeDate: day(get("date")),
			SecurityID: get("security"), Quantity: dec(m["quantity"]), Price: dec(m["price"]),
			NetAmount: *dec(m["net_amount"]), Currency: get("currency")}
		if c := dec(m["commission"]); c != nil {
			tx.Commission = *c
		}
		txs = append(txs, tx)
	}
	mk := daily.NewMarket()
	for _, c := range in.Closes {
		mk.AddPrice("S", daily.Quote{Day: day(c.Date), Value: decimal.RequireFromString(c.Price), Currency: "CAD",
			Source: "yahoo"})
	}
	mk.Done()
	today := day(in.Today)
	input := daily.Input{Txs: txs, Securities: map[string]daily.Security{"S": {Currency: "CAD"}}, Market: mk,
		From: day("2025-03-01"), To: today}
	_, positions := daily.Compute(input)
	flows := daily.SecurityFlows(input, "S")

	var want map[string]json.RawMessage
	fixture(t, "expected/returns.json", &want)
	for name, accounts := range map[string]map[string]bool{"A": {"A": true}, "B": {"B": true},
		"combined": {"A": true, "B": true}} {
		var w struct{ TWR, MWR string }
		if err := json.Unmarshal(want[name], &w); err != nil {
			t.Fatal(err)
		}
		rs := periodReturns(securityDays(positions, flows, accounts, today), today)
		if len(rs) != 2 || rs[0].Key != "ytd" || rs[1].Key != "inception" {
			t.Fatalf("%s periods %+v", name, rs)
		}
		for _, p := range rs {
			for kind, got := range map[string]*decimal.Decimal{"twr": p.TWR.Return, "mwr": p.MWR.Return} {
				exp := map[string]string{"twr": w.TWR, "mwr": w.MWR}[kind]
				if got == nil || got.Sub(decimal.RequireFromString(exp)).Abs().GreaterThan(decimal.New(1, -6)) {
					t.Errorf("%s %s %s = %v, want %s", name, p.Key, kind, got, exp)
				}
			}
			if p.TWR.Quality.Status != "ok" || p.TWR.Annualised {
				t.Errorf("%s %s: %+v", name, p.Key, p.TWR)
			}
		}
	}
}

// A held day without any value makes the period's returns not available, never a made-up number (NFR-4).
func TestSecurityReturnsWithoutValue(t *testing.T) {
	d := func(s string) time.Time { v, _ := time.Parse(time.DateOnly, s); return v }
	v := decimal.NewFromInt(10)
	positions := []daily.Position{
		{AccountID: "A", Date: d("2025-01-02"), MarketValue: &v},
		{AccountID: "A", Date: d("2025-01-03"), Flags: []string{daily.FlagMissingHistory}},
	}
	flows := []daily.SecurityFlow{{AccountID: "A", Date: d("2025-01-02"), In: v}}
	rs := periodReturns(securityDays(positions, flows, map[string]bool{"A": true}, d("2025-01-03")), d("2025-01-03"))
	for _, p := range rs {
		if p.TWR.Return != nil || p.TWR.Reason != NoValue || p.MWR.Return != nil || p.MWR.Reason != NoValue {
			t.Errorf("%s: %+v / %+v", p.Key, p.TWR, p.MWR)
		}
	}
}
