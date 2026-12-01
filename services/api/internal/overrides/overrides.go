// Package overrides implements price and FX overrides (FR-5, AC-13, D-39). An override is one user's statement of a
// day's close or rate to CAD, with a reason. Removing one supersedes it (the row stays, NFR-3) and the provider
// value returns. Every query runs through db.WithUser, so RLS limits it to the signed-in user's rows (D-1).
package overrides

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
	_ "time/tzdata" // America/Toronto in a container without zoneinfo

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/shopspring/decimal"

	"github.com/ombg/portfolio-tracker/services/api/internal/db"
	"github.com/ombg/portfolio-tracker/services/api/internal/db/dbq"
)

var ErrNotFound = errors.New("override not found")

// ValidationError names the field that is wrong; the API returns it as 422.
type ValidationError struct {
	Field   string
	Message string
}

func (e *ValidationError) Error() string { return e.Field + ": " + e.Message }

func invalid(field, message string) error { return &ValidationError{Field: field, Message: message} }

const maxReasonLen = 500

var (
	toronto   = mustLoad("America/Toronto")
	firstDate = time.Date(1970, 1, 1, 0, 0, 0, 0, time.UTC)
	maxPrice  = decimal.New(1, 16) // numeric(24, 8)
	maxRate   = decimal.New(1, 14) // numeric(24, 10)
)

func mustLoad(name string) *time.Location {
	l, err := time.LoadLocation(name)
	if err != nil {
		panic(err)
	}
	return l
}

type Store struct {
	Pool *pgxpool.Pool
	Now  func() time.Time // nil = time.Now; a day after today (Toronto) is refused
}

func (s *Store) today() time.Time {
	now := time.Now
	if s.Now != nil {
		now = s.Now
	}
	y, m, d := now().In(toronto).Date()
	return time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
}

type SecurityRef struct {
	ID     uuid.UUID `json:"id"`
	Symbol *string   `json:"symbol"`
	Name   string    `json:"name"`
}

type Price struct {
	ID           uuid.UUID       `json:"id"`
	Security     SecurityRef     `json:"security"`
	Date         string          `json:"date"`
	Price        decimal.Decimal `json:"price"`
	Currency     string          `json:"currency"`
	Reason       string          `json:"reason"`
	CreatedAt    time.Time       `json:"created_at"`
	SupersededAt *time.Time      `json:"superseded_at"` // set when removed or replaced
}

type FX struct {
	ID           uuid.UUID       `json:"id"`
	Base         string          `json:"base"`
	Quote        string          `json:"quote"`
	Date         string          `json:"date"`
	Rate         decimal.Decimal `json:"rate"`
	Reason       string          `json:"reason"`
	CreatedAt    time.Time       `json:"created_at"`
	SupersededAt *time.Time      `json:"superseded_at"`
}

// PriceInput is POST /api/overrides/prices. The price is in the security's trading currency.
type PriceInput struct {
	SecurityID uuid.UUID        `json:"security_id"`
	Date       string           `json:"date"`
	Price      *decimal.Decimal `json:"price"`
	Reason     string           `json:"reason"`
}

// FXInput is POST /api/overrides/fx: the rate of one unit of base in CAD.
type FXInput struct {
	Base   string           `json:"base"`
	Quote  string           `json:"quote"` // optional; only CAD (D-6)
	Date   string           `json:"date"`
	Rate   *decimal.Decimal `json:"rate"`
	Reason string           `json:"reason"`
}

func (s *Store) day(v string) (time.Time, error) {
	d, err := time.Parse(time.DateOnly, strings.TrimSpace(v))
	if err != nil {
		return time.Time{}, invalid("date", "must be a date YYYY-MM-DD")
	}
	if d.Before(firstDate) || d.After(s.today()) {
		return time.Time{}, invalid("date", "must not be in the future")
	}
	return d, nil
}

func reason(v string) (string, error) {
	r := strings.TrimSpace(v)
	switch {
	case r == "":
		return "", invalid("reason", "a reason is required")
	case len([]rune(r)) > maxReasonLen:
		return "", invalid("reason", fmt.Sprintf("must be at most %d characters", maxReasonLen))
	}
	return r, nil
}

func positive(field string, v *decimal.Decimal, max decimal.Decimal) error {
	switch {
	case v == nil:
		return invalid(field, "is required")
	case !v.IsPositive():
		return invalid(field, "must be greater than 0")
	case v.GreaterThanOrEqual(max):
		return invalid(field, "is too large")
	}
	return nil
}

// ListPrices returns the user's price overrides (active first), optionally one security's.
func (s *Store) ListPrices(ctx context.Context, userID uuid.UUID, securityID *uuid.UUID) ([]Price, error) {
	out := []Price{}
	err := db.WithUser(ctx, s.Pool, userID, func(tx pgx.Tx) error {
		rows, err := dbq.New(tx).ListPriceOverrides(ctx, securityID)
		for _, r := range rows {
			p := Price{ID: r.ID, Security: SecurityRef{ID: r.SecurityID, Name: r.SecurityName},
				Date: r.PriceDate.Format(time.DateOnly), Price: r.Price, Currency: r.Currency, Reason: r.Reason,
				CreatedAt: r.CreatedAt, SupersededAt: r.SupersededAt}
			if r.Symbol != "" {
				sym := r.Symbol
				p.Security.Symbol = &sym
			}
			out = append(out, p)
		}
		return err
	})
	return out, err
}

// CreatePrice stores a price override for a security in the user's ledger; it supersedes the active one of that day.
func (s *Store) CreatePrice(ctx context.Context, userID uuid.UUID, in PriceInput) (*Price, error) {
	d, err := s.day(in.Date)
	if err != nil {
		return nil, err
	}
	if err := positive("price", in.Price, maxPrice); err != nil {
		return nil, err
	}
	why, err := reason(in.Reason)
	if err != nil {
		return nil, err
	}
	var out *Price
	err = db.WithUser(ctx, s.Pool, userID, func(tx pgx.Tx) error {
		q := dbq.New(tx)
		sec, err := q.SecurityInLedger(ctx, in.SecurityID)
		if errors.Is(err, pgx.ErrNoRows) {
			return invalid("security_id", "not a security in your ledger") // another user's look like none (FR-1)
		} else if err != nil {
			return err
		}
		if sec.SecurityType != nil && *sec.SecurityType == "gic" {
			return invalid("security_id", "a GIC is valued at its principal (D-26)")
		}
		if err := q.SupersedeActivePriceOverride(ctx, dbq.SupersedeActivePriceOverrideParams{SecurityID: sec.ID,
			PriceDate: d}); err != nil {
			return err
		}
		r, err := q.InsertPriceOverride(ctx, dbq.InsertPriceOverrideParams{SecurityID: sec.ID, PriceDate: d,
			Price: *in.Price, Currency: sec.TradingCurrency, Reason: why})
		if err != nil {
			return err
		}
		out = &Price{ID: r.ID, Security: SecurityRef{ID: r.SecurityID}, Date: r.PriceDate.Format(time.DateOnly),
			Price: r.Price, Currency: r.Currency, Reason: r.Reason, CreatedAt: r.CreatedAt}
		return nil
	})
	return out, err
}

// RemovePrice supersedes an active price override; the provider price returns.
func (s *Store) RemovePrice(ctx context.Context, userID, id uuid.UUID) error {
	return db.WithUser(ctx, s.Pool, userID, func(tx pgx.Tx) error {
		n, err := dbq.New(tx).SupersedePriceOverride(ctx, id)
		if err == nil && n == 0 {
			return ErrNotFound
		}
		return err
	})
}

func (s *Store) ListFX(ctx context.Context, userID uuid.UUID) ([]FX, error) {
	out := []FX{}
	err := db.WithUser(ctx, s.Pool, userID, func(tx pgx.Tx) error {
		rows, err := dbq.New(tx).ListFXOverrides(ctx)
		for _, r := range rows {
			out = append(out, FX{ID: r.ID, Base: r.Base, Quote: r.Quote, Date: r.RateDate.Format(time.DateOnly),
				Rate: r.Rate, Reason: r.Reason, CreatedAt: r.CreatedAt, SupersededAt: r.SupersededAt})
		}
		return err
	})
	return out, err
}

// CreateFX stores a rate-to-CAD override; it supersedes the active one of that currency and day.
func (s *Store) CreateFX(ctx context.Context, userID uuid.UUID, in FXInput) (*FX, error) {
	base := strings.ToUpper(strings.TrimSpace(in.Base))
	if q := strings.ToUpper(strings.TrimSpace(in.Quote)); q != "" && q != "CAD" {
		return nil, invalid("quote", "only rates to CAD can be overridden")
	}
	if base == "CAD" {
		return nil, invalid("base", "must be a currency other than CAD")
	}
	d, err := s.day(in.Date)
	if err != nil {
		return nil, err
	}
	if err := positive("rate", in.Rate, maxRate); err != nil {
		return nil, err
	}
	why, err := reason(in.Reason)
	if err != nil {
		return nil, err
	}
	var out *FX
	err = db.WithUser(ctx, s.Pool, userID, func(tx pgx.Tx) error {
		q := dbq.New(tx)
		ok, err := q.CurrencyExists(ctx, base)
		if err != nil {
			return err
		}
		if !ok {
			return invalid("base", "unknown currency")
		}
		if err := q.SupersedeActiveFXOverride(ctx, dbq.SupersedeActiveFXOverrideParams{Base: base,
			RateDate: d}); err != nil {
			return err
		}
		r, err := q.InsertFXOverride(ctx, dbq.InsertFXOverrideParams{Base: base, RateDate: d, Rate: *in.Rate,
			Reason: why})
		if err != nil {
			return err
		}
		out = &FX{ID: r.ID, Base: r.Base, Quote: r.Quote, Date: r.RateDate.Format(time.DateOnly), Rate: r.Rate,
			Reason: r.Reason, CreatedAt: r.CreatedAt}
		return nil
	})
	return out, err
}

func (s *Store) RemoveFX(ctx context.Context, userID, id uuid.UUID) error {
	return db.WithUser(ctx, s.Pool, userID, func(tx pgx.Tx) error {
		n, err := dbq.New(tx).SupersedeFXOverride(ctx, id)
		if err == nil && n == 0 {
			return ErrNotFound
		}
		return err
	})
}
