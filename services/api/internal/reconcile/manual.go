package reconcile

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/shopspring/decimal"

	"github.com/ombg/portfolio-tracker/services/api/internal/db"
	"github.com/ombg/portfolio-tracker/services/api/internal/db/dbq"
)

var toronto = func() *time.Location {
	l, err := time.LoadLocation("America/Toronto")
	if err != nil {
		panic(err)
	}
	return l
}()

// ManualLine is one typed line: a security with its quantity, or a currency with its cash balance.
type ManualLine struct {
	SecurityID *uuid.UUID       `json:"security_id"`
	Quantity   *decimal.Decimal `json:"quantity"`
	Currency   *string          `json:"currency"`
	Cash       *decimal.Decimal `json:"cash"`
}

// ManualInput is POST /api/snapshots: a snapshot typed in from a statement (D-11).
type ManualInput struct {
	AccountID uuid.UUID    `json:"account_id"`
	AsOf      string       `json:"as_of"`
	Note      string       `json:"note"`
	Lines     []ManualLine `json:"lines"`
}

func invalid(field, msg string) error { return &ValidationError{field, msg} }

// CreateManual saves a typed snapshot; it supersedes the active one of the account and day, like an import (D-44).
func (s *Store) CreateManual(ctx context.Context, userID uuid.UUID, in ManualInput, now time.Time) (uuid.UUID, error) {
	day, err := time.Parse(time.DateOnly, in.AsOf)
	if err != nil {
		return uuid.Nil, invalid("as_of", "must be a date (YYYY-MM-DD)")
	}
	if day.After(time.Date(now.In(toronto).Year(), now.In(toronto).Month(), now.In(toronto).Day(), 0, 0, 0, 0, time.UTC)) {
		return uuid.Nil, invalid("as_of", "must not be after today")
	}
	note := strings.TrimSpace(in.Note)
	if len([]rune(note)) > 500 {
		return uuid.Nil, invalid("note", "must be at most 500 characters")
	}
	switch {
	case len(in.Lines) == 0:
		return uuid.Nil, invalid("lines", "a snapshot needs at least one line")
	case len(in.Lines) > 500:
		return uuid.Nil, invalid("lines", "at most 500 lines")
	}
	var id uuid.UUID
	err = db.WithUser(ctx, s.Pool, userID, func(tx pgx.Tx) error {
		q := dbq.New(tx)
		if _, err := q.GetAccount(ctx, in.AccountID); errors.Is(err, pgx.ErrNoRows) {
			return invalid("account_id", "not one of your accounts") // another user's looks like none (FR-1)
		} else if err != nil {
			return err
		}
		seen := map[string]bool{}
		var params []dbq.InsertSnapshotLineParams
		for i, l := range in.Lines {
			field := fmt.Sprintf("lines[%d]", i)
			p := dbq.InsertSnapshotLineParams{LineNo: int32(i + 1)}
			switch {
			case l.SecurityID != nil && l.Currency == nil && l.Cash == nil:
				if l.Quantity == nil || !l.Quantity.IsPositive() {
					return invalid(field, "a security line needs a quantity above 0")
				}
				sec, err := q.SecurityInLedger(ctx, *l.SecurityID)
				if errors.Is(err, pgx.ErrNoRows) {
					return invalid(field, "not a security in your ledger")
				} else if err != nil {
					return err
				}
				key := sec.ID.String()
				if seen[key] {
					return invalid(field, "the same security twice")
				}
				seen[key] = true
				p.SecurityID, p.Currency = &sec.ID, sec.TradingCurrency
				p.Quantity = decimal.NullDecimal{Decimal: *l.Quantity, Valid: true}
			case l.Currency != nil && l.SecurityID == nil && l.Quantity == nil:
				cur := strings.ToUpper(strings.TrimSpace(*l.Currency))
				if ok, err := q.CurrencyExists(ctx, cur); err != nil {
					return err
				} else if !ok {
					return invalid(field, "unknown currency")
				}
				if l.Cash == nil {
					return invalid(field, "a cash line needs an amount")
				}
				if seen["cash:"+cur] {
					return invalid(field, "the same currency twice")
				}
				seen["cash:"+cur] = true
				p.Currency, p.Cash = cur, decimal.NullDecimal{Decimal: *l.Cash, Valid: true}
			default:
				return invalid(field, "give security_id and quantity, or currency and cash")
			}
			params = append(params, p)
		}
		if err := q.SupersedeSnapshot(ctx, dbq.SupersedeSnapshotParams{AccountID: in.AccountID, AsOf: day}); err != nil {
			return err
		}
		var notePtr *string
		if note != "" {
			notePtr = &note
		}
		if id, err = q.InsertSnapshot(ctx, dbq.InsertSnapshotParams{AccountID: in.AccountID, AsOf: day, Source: "manual",
			Note: notePtr}); err != nil {
			return err
		}
		for _, p := range params {
			p.SnapshotID = id
			if err := q.InsertSnapshotLine(ctx, p); err != nil {
				return err
			}
		}
		return nil
	})
	return id, err
}
