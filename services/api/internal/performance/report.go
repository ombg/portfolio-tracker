package performance

// The performance report (FR-9, AC-6, AC-7, D-40): for all accounts, registered, non-registered and each account,
// the value now, net contributions, gain, and the time-weighted and money-weighted returns per period. Days up to
// yesterday come from the cache, today is computed on read.

import (
	"context"
	"fmt"
	"sort"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/shopspring/decimal"

	"github.com/ombg/portfolio-tracker/services/api/internal/daily"
	"github.com/ombg/portfolio-tracker/services/api/internal/db"
	"github.com/ombg/portfolio-tracker/services/api/internal/db/dbq"
	"github.com/ombg/portfolio-tracker/services/api/internal/holdings"
	"github.com/ombg/portfolio-tracker/services/api/internal/returns"
)

// Value is a scope's value today and what went into it.
type Value struct {
	Total            *decimal.Decimal `json:"total"` // market value + cash, CAD; nil before any capital
	MarketValue      decimal.Decimal  `json:"market_value"`
	Cash             decimal.Decimal  `json:"cash"`
	Excluded         int              `json:"excluded"` // positions left out (no value of any kind)
	NetContributions decimal.Decimal  `json:"net_contributions"`
	Gain             *decimal.Decimal `json:"gain"` // total - net contributions
	Income           decimal.Decimal  `json:"income"`
	Fees             decimal.Decimal  `json:"fees"`
	Quality          returns.Quality  `json:"data_quality"` // today's flags
}

// PeriodReturns is one period's returns.
type PeriodReturns struct {
	Key string         `json:"key"` // ytd | inception | a year
	TWR returns.Result `json:"twr"`
	MWR returns.Result `json:"mwr"`
}

type ScopeReport struct {
	Scope     string            `json:"scope"`
	Account   *holdings.Account `json:"account"` // for an account scope
	Inception *string           `json:"inception"`
	Value     Value             `json:"value"`
	Returns   []PeriodReturns   `json:"returns"`
}

// Point is a day of the chart: the scope's value and net contributions so far.
type Point struct {
	Date             string          `json:"date"`
	Value            decimal.Decimal `json:"value"`
	NetContributions decimal.Decimal `json:"net_contributions"`
}

// Report is GET /api/performance.
type Report struct {
	AsOf     string        `json:"as_of"` // today, America/Toronto
	Currency string        `json:"currency"`
	Scopes   []ScopeReport `json:"scopes"` // all, registered, non_registered, then each account by name
	Chart    string        `json:"chart_scope"`
	Series   []Point       `json:"series"`
}

// Report refreshes the caller's cache, then reports every scope; series is the chart of chart.
func (s *Store) Report(ctx context.Context, userID uuid.UUID, chart holdings.Scope) (*Report, error) {
	today := s.Today()
	if err := db.AsRequestRole(ctx, s.Pool, func(tx pgx.Tx) error {
		q := dbq.New(tx)
		if _, err := q.MarkMarketDirty(ctx); err != nil {
			return fmt.Errorf("mark market: %w", err)
		}
		_, err := q.PendingUsers(ctx, today.AddDate(0, 0, -1))
		return err
	}); err != nil {
		return nil, err
	}
	if _, err := s.Refresh(ctx, userID); err != nil {
		return nil, err
	}
	var in *inputs
	var cached []dbq.DailyValuesRow
	if err := db.WithUser(ctx, s.Pool, userID, func(tx pgx.Tx) error {
		q := dbq.New(tx)
		var err error
		if in, err = load(ctx, q, today, true); err != nil {
			return err
		}
		cached, err = q.DailyValues(ctx)
		return err
	}); err != nil {
		return nil, err
	}

	accounts := map[string]holdings.Account{}
	var order []holdings.Account
	for _, a := range in.accounts {
		acct := holdings.Account{ID: a.CoreAccount.ID, Name: a.CoreAccount.Name, Type: a.CoreAccount.Type,
			Broker: holdings.Broker{Code: a.BrokerCode, Name: a.BrokerName}, IsRegistered: a.CoreAccount.IsRegistered,
			Management: a.CoreAccount.Management, Status: a.CoreAccount.Status}
		accounts[acct.ID.String()] = acct
		order = append(order, acct)
	}
	if chart.Kind == "account" {
		if _, ok := accounts[chart.AccountID.String()]; !ok {
			return nil, holdings.ErrAccountNotFound
		}
	}

	byAccount := map[string][]daily.Value{}
	for _, r := range cached {
		if !r.Date.Before(today) {
			continue
		}
		id := r.AccountID.String()
		byAccount[id] = append(byAccount[id], daily.Value{AccountID: id, Date: r.Date, MarketValue: r.MarketValueRc,
			Cash: r.CashRc, Flow: r.ExternalFlowRc, Income: r.IncomeRc, Fees: r.FeesRc, Excluded: int(r.Excluded),
			Flags: r.Flags})
	}
	live := in.txs
	live.From, live.To = today, today
	todays, _ := daily.Compute(live)
	for _, v := range todays {
		byAccount[v.AccountID] = append(byAccount[v.AccountID], v)
	}

	rep := &Report{AsOf: today.Format(time.DateOnly), Currency: "CAD", Scopes: []ScopeReport{}, Chart: chart.String(),
		Series: []Point{}}
	scopes := []holdings.Scope{{Kind: "all"}, {Kind: "registered"}, {Kind: "non_registered"}}
	sort.SliceStable(order, func(i, j int) bool { return order[i].Name < order[j].Name })
	for _, a := range order {
		if len(byAccount[a.ID.String()]) > 0 {
			scopes = append(scopes, holdings.Scope{Kind: "account", AccountID: a.ID})
		}
	}
	for _, sc := range scopes {
		days := scopeDays(byAccount, accounts, sc, today)
		sr := scopeReport(sc, days, today)
		if sc.Kind == "account" {
			a := accounts[sc.AccountID.String()]
			sr.Account = &a
		}
		rep.Scopes = append(rep.Scopes, sr)
		if sc == chart {
			rep.Series = series(days)
		}
	}
	return rep, nil
}

func inScope(a holdings.Account, sc holdings.Scope) bool {
	switch sc.Kind {
	case "registered":
		return a.IsRegistered
	case "non_registered":
		return !a.IsRegistered
	case "account":
		return a.ID == sc.AccountID
	}
	return true
}

// scopeDays sums the scope's accounts per day, from its first day to today; an account adds nothing before its
// first row.
func scopeDays(byAccount map[string][]daily.Value, accounts map[string]holdings.Account, sc holdings.Scope,
	today time.Time) []sumDay {
	sums := map[time.Time]*sumDay{}
	var first time.Time
	for id, vs := range byAccount {
		if a, ok := accounts[id]; !ok || !inScope(a, sc) {
			continue
		}
		for _, v := range vs {
			d := sums[v.Date]
			if d == nil {
				d = &sumDay{date: v.Date}
				sums[v.Date] = d
			}
			d.add(v)
			if first.IsZero() || v.Date.Before(first) {
				first = v.Date
			}
		}
	}
	if first.IsZero() {
		return nil
	}
	var out []sumDay
	for d := first; !d.After(today); d = d.AddDate(0, 0, 1) {
		if s := sums[d]; s != nil {
			out = append(out, *s)
		} else { // a day missing from the cache: nothing known, carried as empty but flagged
			out = append(out, sumDay{date: d, flags: []string{"not_computed"}})
		}
	}
	return out
}

type sumDay struct {
	date                         time.Time
	mv, cash, flow, income, fees decimal.Decimal
	excluded                     int
	flags                        []string
}

func (s *sumDay) add(v daily.Value) {
	s.mv, s.cash, s.flow = s.mv.Add(v.MarketValue), s.cash.Add(v.Cash), s.flow.Add(v.Flow)
	s.income, s.fees = s.income.Add(v.Income), s.fees.Add(v.Fees)
	s.excluded += v.Excluded
	s.flags = append(s.flags, v.Flags...)
}

func scopeReport(sc holdings.Scope, days []sumDay, today time.Time) ScopeReport {
	sr := ScopeReport{Scope: sc.String(), Returns: []PeriodReturns{},
		Value: Value{Quality: returns.Quality{Status: "ok", Flags: []returns.FlagCount{}}}}
	if len(days) == 0 {
		return sr
	}
	rdays := make([]returns.Day, len(days))
	for i, d := range days {
		rdays[i] = returns.Day{Date: d.date, Value: d.mv.Add(d.cash), Flow: d.flow, Flags: d.flags}
		sr.Value.NetContributions = sr.Value.NetContributions.Add(d.flow)
		sr.Value.Income = sr.Value.Income.Add(d.income)
		sr.Value.Fees = sr.Value.Fees.Add(d.fees)
	}
	last := days[len(days)-1]
	total := last.mv.Add(last.cash)
	gain := total.Sub(sr.Value.NetContributions)
	sr.Value.Total, sr.Value.Gain = &total, &gain
	sr.Value.MarketValue, sr.Value.Cash, sr.Value.Excluded = last.mv, last.cash, last.excluded
	sr.Value.Quality = returns.NewSeries(rdays[len(rdays)-1:]).TWR(today, today, false).Quality
	s := returns.NewSeries(rdays)
	if start, ok := s.Inception(); ok {
		v := start.Format(time.DateOnly)
		sr.Inception = &v
	}
	for _, p := range s.Periods(today) {
		inception := p.Key == "inception"
		sr.Returns = append(sr.Returns, PeriodReturns{Key: p.Key, TWR: s.TWR(p.From, p.To, inception),
			MWR: s.MWR(p.From, p.To, inception)})
	}
	return sr
}

func series(days []sumDay) []Point {
	out := make([]Point, 0, len(days))
	net := decimal.Zero
	for _, d := range days {
		net = net.Add(d.flow)
		out = append(out, Point{Date: d.date.Format(time.DateOnly), Value: d.mv.Add(d.cash), NetContributions: net})
	}
	return out
}
