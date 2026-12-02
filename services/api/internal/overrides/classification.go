package overrides

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/ombg/portfolio-tracker/services/api/internal/classify"
	"github.com/ombg/portfolio-tracker/services/api/internal/db"
	"github.com/ombg/portfolio-tracker/services/api/internal/db/dbq"
)

// Classification is one user's override of one classification field of a security (D-42).
type Classification struct {
	ID           uuid.UUID   `json:"id"`
	Security     SecurityRef `json:"security"`
	Field        string      `json:"field"`
	Value        string      `json:"value"`
	Reason       string      `json:"reason"`
	CreatedAt    time.Time   `json:"created_at"`
	SupersededAt *time.Time  `json:"superseded_at"`
}

// ClassificationInput is POST /api/overrides/classification.
type ClassificationInput struct {
	SecurityID uuid.UUID `json:"security_id"`
	Field      string    `json:"field"`
	Value      string    `json:"value"`
	Reason     string    `json:"reason"`
}

// ListClassifications returns the user's classification overrides (active first), optionally one security's.
func (s *Store) ListClassifications(ctx context.Context, userID uuid.UUID, securityID *uuid.UUID) ([]Classification, error) {
	out := []Classification{}
	err := db.WithUser(ctx, s.Pool, userID, func(tx pgx.Tx) error {
		rows, err := dbq.New(tx).ListSecurityOverrides(ctx, securityID)
		for _, r := range rows {
			c := Classification{ID: r.ID, Security: SecurityRef{ID: r.SecurityID, Name: r.SecurityName},
				Field: r.Field, Value: r.Value, Reason: r.Reason, CreatedAt: r.CreatedAt, SupersededAt: r.SupersededAt}
			if r.Symbol != "" {
				sym := r.Symbol
				c.Security.Symbol = &sym
			}
			out = append(out, c)
		}
		return err
	})
	return out, err
}

// CreateClassification stores an override for a security in the user's ledger; it supersedes the active one of that
// field. The provider's data stays untouched (FR-5).
func (s *Store) CreateClassification(ctx context.Context, userID uuid.UUID, in ClassificationInput) (*Classification, error) {
	value, err := classify.Normalize(in.Field, in.Value)
	if err != nil {
		var ve *classify.ValidationError
		if errors.As(err, &ve) {
			return nil, invalid(ve.Field, ve.Message)
		}
		return nil, err
	}
	why, err := reason(in.Reason)
	if err != nil {
		return nil, err
	}
	var out *Classification
	err = db.WithUser(ctx, s.Pool, userID, func(tx pgx.Tx) error {
		q := dbq.New(tx)
		sec, err := q.SecurityInLedger(ctx, in.SecurityID)
		if errors.Is(err, pgx.ErrNoRows) {
			return invalid("security_id", "not a security in your ledger") // another user's look like none (FR-1)
		} else if err != nil {
			return err
		}
		if in.Field == classify.Type && sec.SecurityType != nil && *sec.SecurityType == "gic" {
			return invalid("field", "a GIC's type cannot be changed (D-26)")
		}
		if err := q.SupersedeActiveSecurityOverride(ctx, dbq.SupersedeActiveSecurityOverrideParams{
			SecurityID: sec.ID, Field: in.Field}); err != nil {
			return err
		}
		r, err := q.InsertSecurityOverride(ctx, dbq.InsertSecurityOverrideParams{SecurityID: sec.ID, Field: in.Field,
			Value: value, Reason: why})
		if err != nil {
			return err
		}
		out = &Classification{ID: r.ID, Security: SecurityRef{ID: r.SecurityID}, Field: r.Field, Value: r.Value,
			Reason: r.Reason, CreatedAt: r.CreatedAt}
		return nil
	})
	return out, err
}

// RemoveClassification supersedes an active classification override; the default or provider value returns.
func (s *Store) RemoveClassification(ctx context.Context, userID, id uuid.UUID) error {
	return db.WithUser(ctx, s.Pool, userID, func(tx pgx.Tx) error {
		n, err := dbq.New(tx).SupersedeSecurityOverride(ctx, id)
		if err == nil && n == 0 {
			return ErrNotFound
		}
		return err
	})
}
