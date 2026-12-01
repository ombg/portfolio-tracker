package performance

// Per-security returns (FR-9, D-4, D-40): the time-weighted and money-weighted return of one security per account and
// combined across the self-directed accounts (managed ones are account-level only, D-14). The position's daily value
// comes from the cache (today live); buys count at the start of a day, sales, income and return of capital at its end,
// so selling the whole position is a return, not a division by nothing (calculations.md).

import (
	"context"
	"fmt"
	"sort"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/ombg/portfolio-tracker/services/api/internal/daily"
	"github.com/ombg/portfolio-tracker/services/api/internal/db"
	"github.com/ombg/portfolio-tracker/services/api/internal/db/dbq"
	"github.com/ombg/portfolio-tracker/services/api/internal/holdings"
	"github.com/ombg/portfolio-tracker/services/api/internal/returns"
)

// NoValue: a day in the period had a held position without any value, so its return cannot be known.
const NoValue = "no_value"

type AccountReturns struct {
	Account holdings.Account `json:"account"`
	Returns []PeriodReturns  `json:"returns"`
}

type CombinedReturns struct {
	Returns  []PeriodReturns     `json:"returns"`
	Excluded []holdings.Excluded `json:"excluded"` // managed accounts left out (D-14)
}

// SecurityReport is GET /api/securities/{id}/performance.
type SecurityReport struct {
	SecurityID uuid.UUID        `json:"security_id"`
	AsOf       string           `json:"as_of"`
	Accounts   []AccountReturns `json:"accounts"`
	Combined   *CombinedReturns `json:"combined"`
}

// prepare queues new provider data and the day rolling over, then refreshes the caller's cache.
func (s *Store) prepare(ctx context.Context, userID uuid.UUID, today time.Time) error {
	if err := db.AsRequestRole(ctx, s.Pool, func(tx pgx.Tx) error {
		q := dbq.New(tx)
		if _, err := q.MarkMarketDirty(ctx); err != nil {
			return fmt.Errorf("mark market: %w", err)
		}
		_, err := q.PendingUsers(ctx, today.AddDate(0, 0, -1))
		return err
	}); err != nil {
		return err
	}
	_, err := s.Refresh(ctx, userID)
	return err
}

// SecurityReport answers the returns of one security the user holds or held.
func (s *Store) SecurityReport(ctx context.Context, userID, securityID uuid.UUID) (*SecurityReport, error) {
	today := s.Today()
	if err := s.prepare(ctx, userID, today); err != nil {
		return nil, err
	}
	var in *inputs
	var cached []dbq.DailyPositionsOfRow
	if err := db.WithUser(ctx, s.Pool, userID, func(tx pgx.Tx) error {
		q := dbq.New(tx)
		var err error
		if in, err = load(ctx, q, today, true); err != nil {
			return err
		}
		cached, err = q.DailyPositionsOf(ctx, securityID)
		return err
	}); err != nil {
		return nil, err
	}
	sec := securityID.String()
	if _, ok := in.securities[sec]; !ok {
		return nil, holdings.ErrSecurityNotFound // never held, or another user's: the same answer (FR-1)
	}
	var positions []daily.Position
	for _, r := range cached {
		if !r.Date.Before(today) {
			continue
		}
		p := daily.Position{AccountID: r.AccountID.String(), SecurityID: sec, Date: r.Date, Flags: r.Flags}
		if r.MarketValueRc.Valid {
			v := r.MarketValueRc.Decimal
			p.MarketValue = &v
		}
		positions = append(positions, p)
	}
	live := in.txs
	live.From, live.To = today, today
	_, todays := daily.Compute(live)
	for _, p := range todays {
		if p.SecurityID == sec {
			positions = append(positions, p)
		}
	}
	flows := daily.SecurityFlows(in.txs, sec)

	rep := &SecurityReport{SecurityID: securityID, AsOf: today.Format(time.DateOnly), Accounts: []AccountReturns{}}
	held := map[string]bool{}
	for _, p := range positions {
		held[p.AccountID] = true
	}
	for _, f := range flows {
		held[f.AccountID] = true
	}
	var accts []holdings.Account
	for _, a := range in.accounts {
		if held[a.CoreAccount.ID.String()] {
			accts = append(accts, holdings.Account{ID: a.CoreAccount.ID, Name: a.CoreAccount.Name, Type: a.CoreAccount.Type,
				Broker: holdings.Broker{Code: a.BrokerCode, Name: a.BrokerName}, IsRegistered: a.CoreAccount.IsRegistered,
				Management: a.CoreAccount.Management, Status: a.CoreAccount.Status})
		}
	}
	sort.SliceStable(accts, func(i, j int) bool { return accts[i].Name < accts[j].Name })
	combined := map[string]bool{}
	var excluded []holdings.Excluded
	for _, a := range accts {
		id := a.ID.String()
		days := securityDays(positions, flows, map[string]bool{id: true}, today)
		rep.Accounts = append(rep.Accounts, AccountReturns{Account: a, Returns: periodReturns(days, today)})
		if a.Management == "robo" {
			excluded = append(excluded, holdings.Excluded{AccountID: a.ID, Name: a.Name, Reason: "managed_account"})
		} else {
			combined[id] = true
		}
	}
	if len(combined) > 0 {
		if excluded == nil {
			excluded = []holdings.Excluded{}
		}
		days := securityDays(positions, flows, combined, today)
		rep.Combined = &CombinedReturns{Returns: periodReturns(days, today), Excluded: excluded}
	}
	return rep, nil
}

// securityDays sums the positions and flows of the given accounts per day, from the first to today. A transfer
// between two of them is left out: the shares stay in the line.
func securityDays(positions []daily.Position, flows []daily.SecurityFlow, accounts map[string]bool,
	today time.Time) []returns.Day {
	days := map[time.Time]*returns.Day{}
	at := func(d time.Time) *returns.Day {
		if days[d] == nil {
			days[d] = &returns.Day{Date: d}
		}
		return days[d]
	}
	for _, p := range positions {
		if !accounts[p.AccountID] {
			continue
		}
		d := at(p.Date)
		d.Flags = append(d.Flags, p.Flags...)
		if p.MarketValue == nil {
			d.Flags = append(d.Flags, NoValue)
		} else {
			d.Value = d.Value.Add(*p.MarketValue)
		}
	}
	for _, f := range flows {
		if !accounts[f.AccountID] || (f.Counterparty != "" && accounts[f.Counterparty]) {
			continue
		}
		d := at(f.Date)
		d.Flow, d.Out = d.Flow.Add(f.In), d.Out.Add(f.Out)
		d.Flags = append(d.Flags, f.Flags...)
	}
	if len(days) == 0 {
		return nil
	}
	first := today
	for d := range days {
		if d.Before(first) {
			first = d
		}
	}
	var out []returns.Day
	for d := first; !d.After(today); d = d.AddDate(0, 0, 1) {
		if v := days[d]; v != nil {
			out = append(out, *v)
		} else {
			out = append(out, returns.Day{Date: d})
		}
	}
	return out
}

// periodReturns is YTD, each completed year and since inception; a period with a day without value is not
// available.
func periodReturns(days []returns.Day, today time.Time) []PeriodReturns {
	out := []PeriodReturns{}
	s := returns.NewSeries(days)
	for _, p := range s.Periods(today) {
		inception := p.Key == "inception"
		pr := PeriodReturns{Key: p.Key, TWR: s.TWR(p.From, p.To, inception), MWR: s.MWR(p.From, p.To, inception)}
		for _, r := range []*returns.Result{&pr.TWR, &pr.MWR} {
			for _, f := range r.Quality.Flags {
				if f.Code == NoValue {
					r.Return, r.Annualised, r.Reason = nil, false, NoValue
				}
			}
		}
		out = append(out, pr)
	}
	return out
}
