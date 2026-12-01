package income

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/shopspring/decimal"
)

// Golden fixture testdata/synthetic/income (specs/testing.md, D-41): worked by hand, compared as decimals.

func fixture(t *testing.T, file string, into any) {
	t.Helper()
	_, f, _, _ := runtime.Caller(0)
	path := filepath.Join(filepath.Dir(f), "..", "..", "..", "..", "testdata", "synthetic", "income", file)
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(b, into); err != nil {
		t.Fatalf("%s: %v", path, err)
	}
}

func day(s string) time.Time {
	d, err := time.Parse(time.DateOnly, s)
	if err != nil {
		panic(err)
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

func val(s *string) decimal.Decimal {
	if s == nil {
		return decimal.Zero
	}
	return *dec(s)
}

func str(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

type rateRow struct{ Currency, Date, Rate string }

// load reads the input fixture; the rate functions take the newest rate on or before the day.
func load(t *testing.T) Input {
	var f struct {
		Today    string
		Accounts []struct {
			ID, Name string
			Managed  bool
		}
		Securities []struct {
			ID, Type, Currency string
			GICIssuer          string  `json:"gic_issuer"`
			GICRate            *string `json:"gic_rate"`
			GICMaturity        *string `json:"gic_maturity"`
		}
		Transactions []map[string]*string
		Rates        []rateRow
		Holdings     []map[string]*string
		Events       map[string][]struct {
			ExDate   string `json:"ex_date"`
			Amount   string
			Currency string
		}
	}
	fixture(t, "input/ledger.json", &f)
	in := Input{Today: day(f.Today), Accounts: map[string]Account{}, Securities: map[string]Security{},
		Events: map[string][]Event{}}
	for _, a := range f.Accounts {
		in.Accounts[a.ID] = Account{ID: a.ID, Name: a.Name, Managed: a.Managed}
	}
	for _, s := range f.Securities {
		sec := Security{ID: s.ID, Type: s.Type, GICIssuer: s.GICIssuer, GICRate: dec(s.GICRate)}
		if s.GICMaturity != nil {
			m := day(*s.GICMaturity)
			sec.GICMaturity = &m
		}
		in.Securities[s.ID] = sec
	}
	for _, m := range f.Transactions {
		in.Rows = append(in.Rows, Row{ID: str(m["id"]), AccountID: str(m["account"]), Type: str(m["type"]),
			Date: day(str(m["date"])), SecurityID: str(m["security"]), Quantity: dec(m["quantity"]),
			Price: dec(m["price"]), Commission: val(m["commission"]), GrossAmount: dec(m["gross_amount"]),
			NetAmount: val(m["net_amount"]), Currency: str(m["currency"]), FXRateToCAD: dec(m["fx_rate_to_cad"]),
			GroupID: str(m["group"]), RelatedID: str(m["related"]), Withholding: dec(m["withholding_tax"])})
	}
	for _, h := range f.Holdings {
		in.Holdings = append(in.Holdings, Holding{AccountID: str(h["account"]), SecurityID: str(h["security"]),
			Quantity: val(h["quantity"]), BookValueCAD: dec(h["book_value_cad"]),
			MarketValueCAD: dec(h["market_value_cad"]), Price: dec(h["price"]), PriceCurrency: str(h["price_currency"])})
	}
	for id, evs := range f.Events {
		for _, e := range evs {
			in.Events[id] = append(in.Events[id], Event{ExDate: day(e.ExDate),
				Amount: decimal.RequireFromString(e.Amount), Currency: e.Currency})
		}
	}
	rates := f.Rates
	sort.Slice(rates, func(i, j int) bool { return rates[i].Date < rates[j].Date })
	in.RateToCAD = func(c string, d time.Time) *decimal.Decimal {
		var r *decimal.Decimal
		for _, x := range rates {
			if x.Currency == c && x.Date <= d.Format(time.DateOnly) {
				r = dec(&x.Rate)
			}
		}
		return r
	}
	in.RateNow = func(c string) *decimal.Decimal { return in.RateToCAD(c, in.Today) }
	return in
}

type amounts struct {
	Key                     string
	Gross, Withholding, Net *string
	Payments, Excluded      int
	Native                  *struct{ Gross, Withholding, Net string }
}

type expected struct {
	Total      amounts
	Trailing   amounts   `json:"trailing_12m"`
	ByYear     []amounts `json:"by_year"`
	ByQuarter  []amounts `json:"by_quarter"`
	ByMonth    []amounts `json:"by_month"`
	ByAccount  []amounts `json:"by_account"`
	ByCurrency []amounts `json:"by_currency"`
	BySecurity []struct {
		Key, Net    string
		TrailingNet string `json:"trailing_net"`
		Share       string
		Excluded    int
	} `json:"by_security"`
	Payments map[string]struct {
		Kind                    string
		Gross, Withholding, Net string
		GrossCADs               *string `json:"gross_cad"`
		WithholdingCADs         *string `json:"withholding_cad"`
		NetCADs                 *string `json:"net_cad"`
		DripShares              *string `json:"drip_shares"`
		DripAmount              *string `json:"drip_amount"`
		Flags                   []string
	}
	ReturnOfCapital []struct {
		ID, Amount string
		AmountCAD  string `json:"amount_cad"`
	} `json:"return_of_capital"`
	Estimates map[string]struct {
		PaymentsPerYear  int     `json:"payments_per_year"`
		ForwardIncome    *string `json:"forward_income"`
		ForwardIncomeCAD *string `json:"forward_income_cad"`
		ForwardYield     *string `json:"forward_yield"`
		TrailingYield    *string `json:"trailing_yield"`
		YieldOnCost      *string `json:"yield_on_cost"`
		Reason           string
	}
	Forward struct {
		Income, Yield string
		YieldOnCost   string `json:"yield_on_cost"`
		Excluded      int
	}
	Schedule []struct {
		Security  string
		ExDate    string `json:"ex_date"`
		PayDate   string `json:"pay_date"`
		Amount    string
		AmountCAD string `json:"amount_cad"`
	}
}

var tol = decimal.New(1, -9)

// same compares an optional decimal with an optional expected string (within 1e-9).
func same(t *testing.T, what string, got *decimal.Decimal, want *string) {
	t.Helper()
	switch {
	case got == nil && want == nil:
	case got == nil || want == nil:
		t.Errorf("%s: got %v, want %v", what, got, str(want))
	case got.Sub(*dec(want)).Abs().GreaterThan(tol):
		t.Errorf("%s: got %s, want %s", what, got, *want)
	}
}

func sameAmounts(t *testing.T, what string, got Amounts, want amounts) {
	t.Helper()
	same(t, what+" gross", got.Gross, want.Gross)
	same(t, what+" withholding", got.Withholding, want.Withholding)
	same(t, what+" net", got.Net, want.Net)
	if got.Payments != want.Payments || got.Excluded != want.Excluded {
		t.Errorf("%s: %d payments, %d excluded; want %d, %d", what, got.Payments, got.Excluded, want.Payments,
			want.Excluded)
	}
}

func sameGroups(t *testing.T, what string, got []Group, want []amounts) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("%s: %d groups, want %d", what, len(got), len(want))
	}
	for i := range want {
		if got[i].Key != want[i].Key {
			t.Fatalf("%s[%d]: key %s, want %s", what, i, got[i].Key, want[i].Key)
		}
		sameAmounts(t, what+" "+want[i].Key, got[i].Amounts, want[i])
		if w := want[i].Native; w != nil {
			n := got[i].Native
			if n == nil || !n.Gross.Equal(decimal.RequireFromString(w.Gross)) ||
				!n.Withholding.Equal(decimal.RequireFromString(w.Withholding)) ||
				!n.Net.Equal(decimal.RequireFromString(w.Net)) {
				t.Errorf("%s %s native %+v, want %+v", what, want[i].Key, n, *w)
			}
		}
	}
}

func p(s string) *string { return &s }

func TestGolden(t *testing.T) {
	rep := Compute(load(t))
	var want expected
	fixture(t, "expected/income.json", &want)

	sameAmounts(t, "total", rep.Total, want.Total)
	sameAmounts(t, "trailing", rep.Trailing, want.Trailing)
	sameGroups(t, "year", rep.ByYear, want.ByYear)
	sameGroups(t, "quarter", rep.ByQuarter, want.ByQuarter)
	sameGroups(t, "month", rep.ByMonth, want.ByMonth)
	sameGroups(t, "account", rep.ByAccount, want.ByAccount)
	sameGroups(t, "currency", rep.ByCurrency, want.ByCurrency)

	if len(rep.BySecurity) != len(want.BySecurity) {
		t.Fatalf("by security: %d lines, want %d", len(rep.BySecurity), len(want.BySecurity))
	}
	for i, w := range want.BySecurity {
		g := rep.BySecurity[i]
		if g.Key != w.Key {
			t.Fatalf("by security[%d]: %s, want %s", i, g.Key, w.Key)
		}
		same(t, w.Key+" net", g.All.Net, &w.Net)
		same(t, w.Key+" trailing net", g.Trailing.Net, &w.TrailingNet)
		same(t, w.Key+" share", g.Share, &w.Share)
		if g.All.Excluded != w.Excluded {
			t.Errorf("%s excluded %d, want %d", w.Key, g.All.Excluded, w.Excluded)
		}
	}

	byID := map[string]Payment{}
	for _, x := range rep.Payments {
		byID[x.ID] = x
	}
	if len(rep.Payments) != want.Total.Payments {
		t.Errorf("%d payments, want %d", len(rep.Payments), want.Total.Payments)
	}
	for id, w := range want.Payments {
		g, ok := byID[id]
		if !ok {
			t.Errorf("payment %s missing", id)
			continue
		}
		if g.Kind != w.Kind {
			t.Errorf("%s kind %s, want %s", id, g.Kind, w.Kind)
		}
		same(t, id+" gross", &g.Gross, &w.Gross)
		same(t, id+" withholding", &g.Withholding, &w.Withholding)
		same(t, id+" net", &g.Net, &w.Net)
		same(t, id+" gross cad", g.GrossCAD, w.GrossCADs)
		same(t, id+" withholding cad", g.WithholdingCAD, w.WithholdingCADs)
		same(t, id+" net cad", g.NetCAD, w.NetCADs)
		same(t, id+" drip shares", g.DripShares, w.DripShares)
		same(t, id+" drip amount", g.DripAmount, w.DripAmount)
		if strings.Join(g.Flags, ",") != strings.Join(w.Flags, ",") {
			t.Errorf("%s flags %v, want %v", id, g.Flags, w.Flags)
		}
	}
	for _, id := range []string{"w3", "w6", "w10", "w15", "b1", "d13", "r16"} {
		if _, ok := byID[id]; ok {
			t.Errorf("%s is not a payment", id)
		}
	}

	if len(rep.ReturnOfCapital) != len(want.ReturnOfCapital) {
		t.Fatalf("return of capital %+v", rep.ReturnOfCapital)
	}
	for i, w := range want.ReturnOfCapital {
		g := rep.ReturnOfCapital[i]
		if g.ID != w.ID {
			t.Errorf("roc %s, want %s", g.ID, w.ID)
		}
		same(t, "roc amount", &g.Amount, &w.Amount)
		same(t, "roc cad", g.AmountCAD, &w.AmountCAD)
	}

	if len(rep.Estimates) != len(want.Estimates) {
		t.Fatalf("%d estimates, want %d (the managed account has none)", len(rep.Estimates), len(want.Estimates))
	}
	for _, g := range rep.Estimates {
		w, ok := want.Estimates[g.SecurityID]
		if !ok {
			t.Errorf("unexpected estimate for %s", g.SecurityID)
			continue
		}
		if g.Reason != w.Reason || (w.Reason == "" && g.PaymentsPerYear != w.PaymentsPerYear) {
			t.Errorf("%s: %d a year, reason %q; want %d, %q", g.SecurityID, g.PaymentsPerYear, g.Reason,
				w.PaymentsPerYear, w.Reason)
		}
		if w.ForwardIncome != nil {
			same(t, g.SecurityID+" forward income", g.ForwardIncome, w.ForwardIncome)
		}
		same(t, g.SecurityID+" forward income cad", g.ForwardIncomeCAD, w.ForwardIncomeCAD)
		same(t, g.SecurityID+" trailing yield", g.TrailingYield, w.TrailingYield)
		if w.Reason == "" {
			same(t, g.SecurityID+" forward yield", g.ForwardYield, w.ForwardYield)
			same(t, g.SecurityID+" yield on cost", g.YieldOnCost, w.YieldOnCost)
		}
	}
	same(t, "forward income", rep.Forward.Income, &want.Forward.Income)
	same(t, "forward yield", rep.Forward.Yield, &want.Forward.Yield)
	same(t, "forward yield on cost", rep.Forward.YieldOnCost, &want.Forward.YieldOnCost)
	if rep.Forward.Excluded != want.Forward.Excluded {
		t.Errorf("forward excluded %d, want %d", rep.Forward.Excluded, want.Forward.Excluded)
	}

	if len(rep.Schedule) != len(want.Schedule) {
		t.Fatalf("schedule: %d payments, want %d: %+v", len(rep.Schedule), len(want.Schedule), rep.Schedule)
	}
	for i, w := range want.Schedule {
		g := rep.Schedule[i]
		if g.SecurityID != w.Security || g.ExDate != w.ExDate || str(g.PayDate) != w.PayDate {
			t.Errorf("schedule[%d]: %s %s %s, want %s %s %s", i, g.SecurityID, g.ExDate, str(g.PayDate), w.Security,
				w.ExDate, w.PayDate)
		}
		same(t, "schedule amount", &g.Amount, &w.Amount)
		same(t, "schedule amount cad", g.AmountCAD, &w.AmountCAD)
	}
}

// Without any lag history the pay date is unknown; a fund paying three times a year rounds up to quarterly; a
// position without provider dividends has no estimate.
func TestEstimateEdges(t *testing.T) {
	in := Input{Today: day("2025-06-30"), Accounts: map[string]Account{"A": {ID: "A"}},
		Securities: map[string]Security{"S": {ID: "S", Type: "stock"}, "X": {ID: "X", Type: "stock"}},
		Holdings: []Holding{
			{AccountID: "A", SecurityID: "S", Quantity: decimal.NewFromInt(10), Price: dec(p("10")), PriceCurrency: "CAD",
				MarketValueCAD: dec(p("100")), BookValueCAD: dec(p("80"))},
			{AccountID: "A", SecurityID: "X", Quantity: decimal.NewFromInt(1), PriceCurrency: "CAD"},
		},
		Events: map[string][]Event{"S": {
			{ExDate: day("2024-10-01"), Amount: decimal.NewFromInt(1), Currency: "CAD"},
			{ExDate: day("2025-02-01"), Amount: decimal.NewFromInt(1), Currency: "CAD"},
			{ExDate: day("2025-06-01"), Amount: decimal.NewFromInt(1), Currency: "CAD"},
		}}}
	rep := Compute(in)
	if len(rep.Estimates) != 2 {
		t.Fatalf("estimates %+v", rep.Estimates)
	}
	s, x := rep.Estimates[0], rep.Estimates[1]
	if s.PaymentsPerYear != 4 || s.ForwardIncomeCAD == nil || s.ForwardIncomeCAD.String() != "40" {
		t.Errorf("S: %+v", s)
	}
	if x.Reason != NoDividendData || x.ForwardIncomeCAD != nil || x.TrailingYield != nil {
		t.Errorf("X: %+v", x)
	}
	if len(rep.Schedule) == 0 || rep.Schedule[0].PayDate != nil || rep.Schedule[0].ExDate != "2025-09-01" {
		t.Errorf("schedule %+v", rep.Schedule)
	}
	if rep.Forward.Excluded != 1 || rep.Forward.Income.String() != "40" {
		t.Errorf("forward %+v", rep.Forward)
	}
}

// Boundaries (calculations.md): trailing 12 months exclude the day a year ago; the year of ex-dates for the
// payments per year excludes its first day; the schedule starts after today; a quarterly payer is recent while its
// latest ex-date is at most 136 days (1.5 x 365 / 4) ago.
func TestBoundaries(t *testing.T) {
	one := decimal.NewFromInt(1)
	cad := func(id, date string) Row {
		return Row{ID: id, AccountID: "A", Type: "DIVIDEND", Date: day(date), SecurityID: "S", NetAmount: one,
			Currency: "CAD"}
	}
	base := func(latest string) Input {
		l := day(latest)
		return Input{Today: day("2025-06-30"), Accounts: map[string]Account{"A": {ID: "A"}},
			Securities: map[string]Security{"S": {ID: "S", Type: "stock"}},
			Rows:       []Row{cad("old", "2024-06-30"), cad("new", "2024-07-01")},
			Holdings: []Holding{{AccountID: "A", SecurityID: "S", Quantity: one, Price: &one, PriceCurrency: "CAD",
				MarketValueCAD: &one, BookValueCAD: &one}},
			Events: map[string][]Event{"S": {
				// Exactly a year before the latest: not counted, so 4 in the year, not 5.
				{ExDate: l.AddDate(-1, 0, 0), Amount: one, Currency: "CAD"},
				{ExDate: l.AddDate(0, -9, 0), Amount: one, Currency: "CAD"},
				{ExDate: l.AddDate(0, -6, 0), Amount: one, Currency: "CAD"},
				{ExDate: l.AddDate(0, -3, 0), Amount: one, Currency: "CAD"},
				{ExDate: l, Amount: one, Currency: "CAD"},
			}}}
	}
	rep := Compute(base("2025-03-30")) // the next ex-date would be today
	if rep.Trailing.Payments != 1 || rep.Total.Payments != 2 {
		t.Errorf("trailing %d of %d payments, want 1 of 2", rep.Trailing.Payments, rep.Total.Payments)
	}
	if e := rep.Estimates[0]; e.PaymentsPerYear != 4 || e.Reason != "" {
		t.Fatalf("estimate %+v", e)
	}
	if len(rep.Schedule) == 0 || rep.Schedule[0].ExDate != "2025-09-30" {
		t.Errorf("schedule starts %+v, want after today", rep.Schedule)
	}
	if e := Compute(base("2025-02-14")).Estimates[0]; e.Reason != "" { // 136 days ago: still recent
		t.Errorf("136 days: %+v", e)
	}
	if e := Compute(base("2025-02-13")).Estimates[0]; e.Reason != NoRecentDividends {
		t.Errorf("137 days: %+v", e)
	}
	// Semi-annual: the ex-date exactly a year before the latest is not counted (2 a year, not 3 -> 4).
	in := base("2025-03-30")
	ev := in.Events["S"]
	in.Events["S"] = []Event{ev[0], ev[2], ev[4]}
	if e := Compute(in).Estimates[0]; e.PaymentsPerYear != 2 {
		t.Errorf("semi-annual: %d a year", e.PaymentsPerYear)
	}
}
