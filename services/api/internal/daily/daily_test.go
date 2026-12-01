package daily

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/shopspring/decimal"

	"github.com/ombg/portfolio-tracker/services/api/internal/calc"
)

// Golden fixture testdata/synthetic/daily_values (specs/testing.md): hand-computed, compared exactly as decimals.

func fixture(t *testing.T, file string, into any) {
	t.Helper()
	_, f, _, _ := runtime.Caller(0)
	path := filepath.Join(filepath.Dir(f), "..", "..", "..", "..", "testdata", "synthetic", "daily_values", file)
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

func dec(s *string) *decimal.Decimal {
	if s == nil {
		return nil
	}
	d := decimal.RequireFromString(*s)
	return &d
}

func load(t *testing.T) Input {
	var led struct {
		Transactions []map[string]*string
	}
	fixture(t, "input/ledger.json", &led)
	var txs []calc.Tx
	for _, m := range led.Transactions {
		get := func(k string) string {
			if v := m[k]; v != nil {
				return *v
			}
			return ""
		}
		tx := calc.Tx{ID: get("id"), AccountID: get("account"), Type: get("type"), TradeDate: day(t, get("date")),
			SecurityID: get("security"), Quantity: dec(m["quantity"]), Price: dec(m["price"]),
			GrossAmount: dec(m["gross_amount"]), NetAmount: *dec(m["net_amount"]), Currency: get("currency"),
			FXRateToCAD: dec(m["fx_rate_to_cad"]), GroupID: get("group"), Counterparty: get("counterparty")}
		if c := dec(m["commission"]); c != nil {
			tx.Commission = *c
		}
		txs = append(txs, tx)
	}
	var mk struct {
		Securities map[string]struct{ Currency string }
		Prices     []struct{ Security, Date, Price, Currency, Source, Override string }
		Rates      []struct{ Currency, Date, Rate, Source string }
	}
	fixture(t, "input/market.json", &mk)
	m := NewMarket()
	secs := map[string]Security{}
	for id, s := range mk.Securities {
		secs[id] = Security{Currency: s.Currency}
	}
	for _, p := range mk.Prices {
		m.AddPrice(p.Security, Quote{Day: day(t, p.Date), Value: decimal.RequireFromString(p.Price),
			Currency: p.Currency, Source: p.Source, OverrideID: p.Override})
	}
	for _, r := range mk.Rates {
		m.AddRate(r.Currency, Quote{Day: day(t, r.Date), Value: decimal.RequireFromString(r.Rate), Source: r.Source})
	}
	m.Done()
	return Input{Txs: txs, Securities: secs, Market: m, From: day(t, "2025-03-03"), To: day(t, "2025-03-10")}
}

type wantValue struct {
	Account, Date, MarketValue, Cash, Flow, Income, Fees string
	Flags                                                []string
}

func (w *wantValue) UnmarshalJSON(b []byte) error {
	var m struct {
		Account, Date            string
		MarketValue              string `json:"market_value"`
		Cash, Flow, Income, Fees string
		Flags                    []string
	}
	if err := json.Unmarshal(b, &m); err != nil {
		return err
	}
	*w = wantValue{m.Account, m.Date, m.MarketValue, m.Cash, m.Flow, m.Income, m.Fees, m.Flags}
	return nil
}

func eq(a decimal.Decimal, b string) bool { return a.Equal(decimal.RequireFromString(b)) }

func TestDailyValuesGolden(t *testing.T) {
	in := load(t)
	var want struct {
		Values    []wantValue
		Positions []map[string]string
	}
	fixture(t, "expected/values.json", &want)
	values, positions := Compute(in)
	if len(values) != len(want.Values) {
		t.Fatalf("%d values, want %d", len(values), len(want.Values))
	}
	got := map[string]Value{}
	for _, v := range values {
		got[v.AccountID+" "+v.Date.Format(time.DateOnly)] = v
	}
	for _, w := range want.Values {
		v, ok := got[w.Account+" "+w.Date]
		if !ok {
			t.Errorf("%s %s: missing", w.Account, w.Date)
			continue
		}
		if !eq(v.MarketValue, w.MarketValue) || !eq(v.Cash, w.Cash) || !eq(v.Flow, w.Flow) || !eq(v.Income, w.Income) ||
			!eq(v.Fees, w.Fees) || strings.Join(v.Flags, ",") != strings.Join(w.Flags, ",") {
			t.Errorf("%s %s: mv %s cash %s flow %s income %s fees %s flags %v; want %+v", w.Account, w.Date, v.MarketValue,
				v.Cash, v.Flow, v.Income, v.Fees, v.Flags, w)
		}
	}
	// The internal transfer cancels for a scope with both accounts (D-4, D-27).
	if a, b := got["A 2025-03-05"].Flow, got["B 2025-03-05"].Flow; !a.Add(b).IsZero() {
		t.Errorf("internal transfer flows %s + %s do not cancel", a, b)
	}
	for _, w := range want.Positions {
		var p *Position
		for i := range positions {
			q := &positions[i]
			if q.AccountID == w["account"] && q.SecurityID == w["security"] && q.Date.Format(time.DateOnly) == w["date"] {
				p = q
			}
		}
		if p == nil {
			t.Errorf("position %v missing", w)
			continue
		}
		if !eq(p.Quantity, w["quantity"]) || p.Price == nil || !eq(*p.Price, w["price"]) || p.PriceSource != w["price_source"] ||
			p.PriceDate.Format(time.DateOnly) != w["price_date"] || p.PriceOverride != w["override"] ||
			p.MarketValue == nil || !eq(*p.MarketValue, w["market_value"]) {
			t.Errorf("position %v: got %+v", w, *p)
		}
		if r := w["fx_rate"]; r != "" && (p.FXRate == nil || !eq(*p.FXRate, r) || p.FXSource != w["fx_source"]) {
			t.Errorf("position %v: fx %v %s", w, p.FXRate, p.FXSource)
		}
	}
}

// A recompute from any day gives the same rows from that day on as a full one (D-13: deterministic, forward).
func TestRecomputeFromAnyDay(t *testing.T) {
	in := load(t)
	all, allPos := Compute(in)
	for d := in.From; !d.After(in.To); d = d.AddDate(0, 0, 1) {
		part := in
		part.From = d
		vs, ps := Compute(part)
		var wantV []Value
		for _, v := range all {
			if !v.Date.Before(d) {
				wantV = append(wantV, v)
			}
		}
		var wantP []Position
		for _, p := range allPos {
			if !p.Date.Before(d) {
				wantP = append(wantP, p)
			}
		}
		if !reflect.DeepEqual(vs, wantV) || !reflect.DeepEqual(ps, wantP) {
			t.Errorf("from %s: rows differ from the full computation", d.Format(time.DateOnly))
		}
	}
}

func TestStaleAndMissing(t *testing.T) {
	d := func(s string) time.Time { return day(t, s) }
	q := func(s string) *string { return &s }
	m := NewMarket()
	m.AddPrice("S", Quote{Day: d("2025-01-02"), Value: decimal.NewFromInt(10), Currency: "CAD", Source: "yahoo"})
	m.AddPrice("U", Quote{Day: d("2025-01-02"), Value: decimal.NewFromInt(10), Currency: "EUR", Source: "yahoo"})
	m.Done()
	txs := []calc.Tx{
		{ID: "1", AccountID: "A", Type: "BUY", TradeDate: d("2025-01-02"), SecurityID: "S", Quantity: dec(q("1")),
			Price: dec(q("10")), NetAmount: decimal.NewFromInt(-10), Currency: "CAD"},
		{ID: "2", AccountID: "A", Type: "BUY", TradeDate: d("2025-01-02"), SecurityID: "U", Quantity: dec(q("1")),
			Price: dec(q("10")), NetAmount: decimal.NewFromInt(-10), Currency: "EUR", FXRateToCAD: dec(q("1.5"))},
		{ID: "3", AccountID: "A", Type: "SELL", TradeDate: d("2025-01-03"), SecurityID: "N", Quantity: dec(q("1")),
			Price: dec(q("5")), NetAmount: decimal.NewFromInt(5), Currency: "CAD"},
	}
	vs, _ := Compute(Input{Txs: txs, Securities: map[string]Security{}, Market: m, From: d("2025-01-02"), To: d("2025-01-08")})
	last := vs[len(vs)-1]
	// S: close 6 days old -> stale; U: no EUR rate -> left out; N: sold without history -> left out; EUR cash too.
	want := []string{FlagFXMissing, FlagMissingHistory, FlagStalePrice}
	if !reflect.DeepEqual(last.Flags, want) || last.Excluded != 2 || !last.MarketValue.Equal(decimal.NewFromInt(10)) {
		t.Errorf("last day: %+v", last)
	}
	if !reflect.DeepEqual(vs[0].Flags, []string{FlagFXMissing}) {
		t.Errorf("first day flags %v", vs[0].Flags)
	}
}

// A receiving leg dated before its giving leg counts when the shares arrive, so the legs still cancel (D-40).
func TestEarlyReceivingLeg(t *testing.T) {
	d := func(s string) time.Time { return day(t, s) }
	q := func(s string) *decimal.Decimal { v := decimal.RequireFromString(s); return &v }
	m := NewMarket()
	m.AddPrice("S", Quote{Day: d("2025-01-01"), Value: decimal.NewFromInt(10), Currency: "CAD", Source: "yahoo"})
	m.AddPrice("S", Quote{Day: d("2025-01-03"), Value: decimal.NewFromInt(12), Currency: "CAD", Source: "yahoo"})
	m.Done()
	txs := []calc.Tx{
		{ID: "1", AccountID: "A", Type: "BUY", TradeDate: d("2025-01-01"), SecurityID: "S", Quantity: q("5"), Price: q("10"),
			NetAmount: decimal.NewFromInt(-50), Currency: "CAD"},
		{ID: "2", AccountID: "B", Type: "TRANSFER_IN", TradeDate: d("2025-01-02"), SecurityID: "S", Quantity: q("5"),
			Currency: "CAD", GroupID: "g", Counterparty: "A"},
		{ID: "3", AccountID: "A", Type: "TRANSFER_OUT", TradeDate: d("2025-01-03"), SecurityID: "S", Quantity: q("-5"),
			Currency: "CAD", GroupID: "g", Counterparty: "B"},
	}
	vs, _ := Compute(Input{Txs: txs, Securities: map[string]Security{}, Market: m, From: d("2025-01-01"), To: d("2025-01-03")})
	flows := map[string]string{}
	for _, v := range vs {
		flows[v.AccountID+" "+v.Date.Format(time.DateOnly)] = v.Flow.String() + "/" + v.MarketValue.String()
	}
	want := map[string]string{"A 2025-01-01": "0/50", "A 2025-01-02": "0/50", "A 2025-01-03": "-60/0",
		"B 2025-01-02": "0/0", "B 2025-01-03": "60/60"}
	if !reflect.DeepEqual(flows, want) {
		t.Errorf("flows/values %v, want %v", flows, want)
	}
}
