// Package performance keeps the daily valuation cache (D-13, D-40) and answers the performance report (FR-9). The
// cache holds each account's days up to yesterday (America/Toronto); today is computed on read. Every query runs
// through db.WithUser, so RLS limits it to one user's rows (D-1); only core.recalc_mark_market() and
// core.recalc_pending() look across users, and they return counts and user ids.
package performance

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"
	"time"
	_ "time/tzdata" // America/Toronto in a container without zoneinfo

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/shopspring/decimal"

	"github.com/ombg/portfolio-tracker/services/api/internal/daily"
	"github.com/ombg/portfolio-tracker/services/api/internal/db"
	"github.com/ombg/portfolio-tracker/services/api/internal/db/dbq"
	"github.com/ombg/portfolio-tracker/services/api/internal/holdings"
)

var toronto = func() *time.Location {
	l, err := time.LoadLocation("America/Toronto")
	if err != nil {
		panic(err)
	}
	return l
}()

// closeTime is 16:00 in Toronto on day: when an override counts as observed (market-data.md, Overrides).
func closeTime(day time.Time) time.Time {
	return time.Date(day.Year(), day.Month(), day.Day(), 16, 0, 0, 0, toronto).UTC()
}

func dayIn(t time.Time) time.Time {
	y, m, d := t.In(toronto).Date()
	return time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
}

type Store struct {
	Pool *pgxpool.Pool
	Now  func() time.Time // nil = time.Now
}

func (s *Store) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

// Today is the current day in Toronto; the cache ends the day before.
func (s *Store) Today() time.Time { return dayIn(s.now()) }

const insertBatch = 5000

// inputs is the user's ledger and market data, read in one RLS transaction.
type inputs struct {
	txs        daily.Input
	accounts   []dbq.ListAccountsRow
	securities map[string]daily.Security
}

// load reads the ledger, the user's securities and their market data; live adds today's newest provider prices and
// rates (intraday) for the live day.
func load(ctx context.Context, q *dbq.Queries, today time.Time, live bool) (*inputs, error) {
	in := &inputs{securities: map[string]daily.Security{}}
	accts, err := q.ListAccounts(ctx, true)
	if err != nil {
		return nil, fmt.Errorf("accounts: %w", err)
	}
	in.accounts = accts
	rows, err := q.LedgerForReplay(ctx)
	if err != nil {
		return nil, fmt.Errorf("ledger: %w", err)
	}
	for _, r := range rows {
		in.txs.Txs = append(in.txs.Txs, holdings.ToTx(r))
	}
	secs, err := q.HeldSecurities(ctx)
	if err != nil {
		return nil, fmt.Errorf("securities: %w", err)
	}
	ids := make([]uuid.UUID, 0, len(secs))
	for _, s := range secs {
		in.securities[s.ID.String()] = daily.Security{GIC: s.SecurityType != nil && *s.SecurityType == "gic",
			Currency: s.TradingCurrency}
		ids = append(ids, s.ID)
	}
	m := daily.NewMarket()
	closes, err := q.ClosesOf(ctx, ids)
	if err != nil {
		return nil, fmt.Errorf("closes: %w", err)
	}
	for _, c := range closes {
		m.AddPrice(c.SecurityID.String(), daily.Quote{Day: c.TradeDate, Value: c.Price, Currency: c.Currency,
			Source: c.Source, ObservedAt: c.ObservedAt})
	}
	po, err := q.ActivePriceOverrides(ctx) // RLS: the user's own
	if err != nil {
		return nil, fmt.Errorf("price overrides: %w", err)
	}
	for _, o := range po {
		m.AddPrice(o.SecurityID.String(), daily.Quote{Day: o.PriceDate, Value: o.Price, Currency: o.Currency,
			Source: daily.SourceOverride, ObservedAt: closeTime(o.PriceDate), OverrideID: o.ID.String()})
	}
	rates, err := q.DailyRatesToCAD(ctx)
	if err != nil {
		return nil, fmt.Errorf("daily rates: %w", err)
	}
	for _, r := range rates {
		m.AddRate(r.Base, daily.Quote{Day: r.RateDate, Value: r.Rate, Source: r.Source, ObservedAt: closeTime(r.RateDate)})
	}
	fo, err := q.ActiveFXOverrides(ctx)
	if err != nil {
		return nil, fmt.Errorf("fx overrides: %w", err)
	}
	for _, o := range fo {
		m.AddRate(o.Base, daily.Quote{Day: o.RateDate, Value: o.Rate, Source: daily.SourceOverride,
			ObservedAt: closeTime(o.RateDate), OverrideID: o.ID.String()})
	}
	if live {
		lp, err := q.LatestPrices(ctx, ids)
		if err != nil {
			return nil, fmt.Errorf("latest prices: %w", err)
		}
		for _, p := range lp {
			if dayIn(p.ObservedAt).Equal(today) && p.Kind == "intraday" {
				m.AddPrice(p.SecurityID.String(), daily.Quote{Day: today, Value: p.Price, Currency: p.Currency,
					Source: p.Source, ObservedAt: p.ObservedAt})
			}
		}
		lr, err := q.LatestRatesToCAD(ctx)
		if err != nil {
			return nil, fmt.Errorf("latest rates: %w", err)
		}
		for _, r := range lr {
			if dayIn(r.ObservedAt).Equal(today) && r.Kind == "intraday" {
				m.AddRate(r.Base, daily.Quote{Day: today, Value: r.Rate, Source: r.Source, ObservedAt: r.ObservedAt})
			}
		}
	}
	m.Done()
	in.txs.Market = m
	in.txs.Securities = in.securities
	return in, nil
}

// Refresh brings the user's queued accounts up to date to yesterday: their rows from the queued day on are deleted
// and computed again from a replay of the whole ledger, so the result does not depend on where it starts (D-13).
// It returns the number of accounts refreshed.
func (s *Store) Refresh(ctx context.Context, userID uuid.UUID) (int, error) {
	yesterday := s.Today().AddDate(0, 0, -1)
	done := 0
	err := db.WithUser(ctx, s.Pool, userID, func(tx pgx.Tx) error {
		q := dbq.New(tx)
		if err := q.LockUserRecalc(ctx, userID); err != nil {
			return fmt.Errorf("lock: %w", err)
		}
		queued, err := q.QueuedAccounts(ctx)
		if err != nil || len(queued) == 0 {
			return err
		}
		in, err := load(ctx, q, yesterday, false)
		if err != nil {
			return err
		}
		from := map[string]time.Time{}
		inp := in.txs
		inp.Accounts = map[string]bool{}
		inp.To = yesterday
		for i, a := range queued {
			id := a.AccountID.String()
			from[id] = a.FromDate
			inp.Accounts[id] = true
			if i == 0 || a.FromDate.Before(inp.From) {
				inp.From = a.FromDate
			}
		}
		var values []daily.Value
		var positions []daily.Position
		if !inp.From.After(yesterday) {
			values, positions = daily.Compute(inp)
		}
		for _, a := range queued {
			if err := q.DeleteDailyValuesFrom(ctx, dbq.DeleteDailyValuesFromParams{AccountID: a.AccountID,
				FromDate: a.FromDate}); err != nil {
				return fmt.Errorf("delete values: %w", err)
			}
			if err := q.DeleteDailyPositionsFrom(ctx, dbq.DeleteDailyPositionsFromParams{AccountID: a.AccountID,
				FromDate: a.FromDate}); err != nil {
				return fmt.Errorf("delete positions: %w", err)
			}
		}
		if err := writeValues(ctx, q, values, from); err != nil {
			return err
		}
		if err := writePositions(ctx, q, positions, from); err != nil {
			return err
		}
		for _, a := range queued {
			if err := q.DequeueAccount(ctx, dbq.DequeueAccountParams{AccountID: a.AccountID,
				EnqueuedAt: a.EnqueuedAt}); err != nil {
				return fmt.Errorf("dequeue: %w", err)
			}
		}
		done = len(queued)
		return nil
	})
	return done, err
}

func dateOrEmpty(t *time.Time) string {
	if t == nil {
		return ""
	}
	return t.Format(time.DateOnly)
}

func decOrNil(d *decimal.Decimal) *decimal.Decimal { return d }

func orNil(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

type valueRow struct {
	AccountID string          `json:"account_id"`
	Day       string          `json:"day"`
	MV        decimal.Decimal `json:"mv"`
	Cash      decimal.Decimal `json:"cash"`
	Flow      decimal.Decimal `json:"flow"`
	Income    decimal.Decimal `json:"income"`
	Fees      decimal.Decimal `json:"fees"`
	Excluded  int             `json:"excluded"`
	Flags     []string        `json:"flags"`
}

func writeValues(ctx context.Context, q *dbq.Queries, values []daily.Value, from map[string]time.Time) error {
	var batch []valueRow
	flush := func() error {
		if len(batch) == 0 {
			return nil
		}
		b, err := json.Marshal(batch)
		if err != nil {
			return err
		}
		batch = batch[:0]
		if err := q.InsertDailyValues(ctx, b); err != nil {
			return fmt.Errorf("insert values: %w", err)
		}
		return nil
	}
	for _, v := range values {
		if f, ok := from[v.AccountID]; !ok || v.Date.Before(f) {
			continue
		}
		batch = append(batch, valueRow{AccountID: v.AccountID, Day: v.Date.Format(time.DateOnly), MV: v.MarketValue,
			Cash: v.Cash, Flow: v.Flow, Income: v.Income, Fees: v.Fees, Excluded: v.Excluded, Flags: v.Flags})
		if len(batch) == insertBatch {
			if err := flush(); err != nil {
				return err
			}
		}
	}
	return flush()
}

type positionRow struct {
	AccountID       string           `json:"account_id"`
	SecurityID      string           `json:"security_id"`
	Day             string           `json:"day"`
	Quantity        decimal.Decimal  `json:"quantity"`
	BookCurrency    *string          `json:"book_currency"`
	BookValue       *decimal.Decimal `json:"book_value"`
	BookValueRC     *decimal.Decimal `json:"book_value_rc"`
	Price           *decimal.Decimal `json:"price"`
	PriceCurrency   *string          `json:"price_currency"`
	PriceSource     *string          `json:"price_source"`
	PriceDate       *string          `json:"price_date"`
	PriceOverrideID *string          `json:"price_override_id"`
	FXRate          *decimal.Decimal `json:"fx_rate"`
	FXSource        *string          `json:"fx_source"`
	FXDate          *string          `json:"fx_date"`
	MarketValue     *decimal.Decimal `json:"market_value"`
	Flags           []string         `json:"flags"`
}

func writePositions(ctx context.Context, q *dbq.Queries, ps []daily.Position, from map[string]time.Time) error {
	var batch []positionRow
	flush := func() error {
		if len(batch) == 0 {
			return nil
		}
		b, err := json.Marshal(batch)
		if err != nil {
			return err
		}
		batch = batch[:0]
		if err := q.InsertDailyPositions(ctx, b); err != nil {
			return fmt.Errorf("insert positions: %w", err)
		}
		return nil
	}
	for _, p := range ps {
		if f, ok := from[p.AccountID]; !ok || p.Date.Before(f) {
			continue
		}
		flags := p.Flags
		if flags == nil {
			flags = []string{}
		}
		batch = append(batch, positionRow{AccountID: p.AccountID, SecurityID: p.SecurityID,
			Day: p.Date.Format(time.DateOnly), Quantity: p.Quantity, BookCurrency: orNil(p.BookCurrency),
			BookValue: decOrNil(p.Cost), BookValueRC: decOrNil(p.CostCAD), Price: p.Price,
			PriceCurrency: orNil(p.PriceCurrency), PriceSource: orNil(p.PriceSource),
			PriceDate: orNil(dateOrEmpty(p.PriceDate)), PriceOverrideID: orNil(p.PriceOverride), FXRate: p.FXRate,
			FXSource: orNil(p.FXSource), FXDate: orNil(dateOrEmpty(p.FXDate)), MarketValue: p.MarketValue, Flags: flags})
		if len(batch) == insertBatch {
			if err := flush(); err != nil {
				return err
			}
		}
	}
	return flush()
}

// Tick marks accounts dirty for new provider data and the day rolling over, then refreshes every user with work.
func (s *Store) Tick(ctx context.Context) error {
	var users []uuid.UUID
	err := db.AsRequestRole(ctx, s.Pool, func(tx pgx.Tx) error {
		q := dbq.New(tx)
		if _, err := q.MarkMarketDirty(ctx); err != nil {
			return fmt.Errorf("mark market: %w", err)
		}
		var err error
		users, err = q.PendingUsers(ctx, s.Today().AddDate(0, 0, -1))
		return err
	})
	if err != nil {
		return err
	}
	var errs []string
	for _, u := range users {
		if _, err := s.Refresh(ctx, u); err != nil {
			errs = append(errs, err.Error())
		}
	}
	if len(errs) > 0 {
		return fmt.Errorf("refresh: %s", strings.Join(errs, "; "))
	}
	return nil
}

// Run ticks every interval until ctx ends (the background worker of D-13).
func (s *Store) Run(ctx context.Context, interval time.Duration) {
	for {
		if err := s.Tick(ctx); err != nil && ctx.Err() == nil {
			slog.Warn("valuation cache", "error", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(interval):
		}
	}
}
