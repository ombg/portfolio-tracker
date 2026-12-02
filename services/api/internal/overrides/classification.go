package overrides

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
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

// ClassificationChange is one cell of the bulk editor or a CSV file (D-43): Value sets the user's override of that
// field, nil removes the active one so the provider's or the default value returns.
type ClassificationChange struct {
	SecurityID uuid.UUID `json:"security_id"`
	Field      string    `json:"field"`
	Value      *string   `json:"value"`
}

// ClassificationBatch is POST /api/overrides/classification/batch: changes saved together under one reason.
type ClassificationBatch struct {
	Reason  string                 `json:"reason"`
	Changes []ClassificationChange `json:"changes"`
}

// BatchResult counts what a batch did; a value equal to the active override, or a removal with none, is unchanged.
type BatchResult struct {
	Created   int `json:"created"`
	Removed   int `json:"removed"`
	Unchanged int `json:"unchanged"`
}

// ItemError is what is wrong with one change of a batch, by its index.
type ItemError struct {
	Index   int    `json:"index"`
	Field   string `json:"field"`
	Message string `json:"message"`
}

// BatchError rejects a whole batch: nothing is saved unless every change is valid.
type BatchError struct{ Items []ItemError }

func (e *BatchError) Error() string { return fmt.Sprintf("%d invalid changes", len(e.Items)) }

const maxBatch = 2000

// ApplyClassifications saves a batch of classification changes in one transaction (all or nothing). Each set value
// supersedes the active override of its field like CreateClassification; the rows stay (NFR-3).
func (s *Store) ApplyClassifications(ctx context.Context, userID uuid.UUID, in ClassificationBatch) (*BatchResult, error) {
	why, err := reason(in.Reason)
	if err != nil {
		return nil, err
	}
	switch {
	case len(in.Changes) == 0:
		return nil, invalid("changes", "no changes")
	case len(in.Changes) > maxBatch:
		return nil, invalid("changes", fmt.Sprintf("at most %d changes at once", maxBatch))
	}
	type cell struct {
		sec   uuid.UUID
		field string
	}
	values := make([]*string, len(in.Changes))
	var items []ItemError
	seen := map[cell]int{}
	for i, c := range in.Changes {
		k := cell{c.SecurityID, c.Field}
		if j, dup := seen[k]; dup {
			items = append(items, ItemError{i, "field", fmt.Sprintf("the same security and field as change %d", j)})
			continue
		}
		seen[k] = i
		if c.Value == nil {
			if !slices.Contains(classify.Fields, c.Field) {
				items = append(items, ItemError{i, "field", "must be one of: " + strings.Join(classify.Fields, ", ")})
			}
			continue
		}
		v, err := classify.Normalize(c.Field, *c.Value)
		var ve *classify.ValidationError
		if errors.As(err, &ve) {
			items = append(items, ItemError{i, ve.Field, ve.Message})
			continue
		} else if err != nil {
			return nil, err
		}
		values[i] = &v
	}
	out := &BatchResult{}
	err = db.WithUser(ctx, s.Pool, userID, func(tx pgx.Tx) error {
		q := dbq.New(tx)
		active := map[cell]dbq.ActiveSecurityOverridesRow{}
		rows, err := q.ActiveSecurityOverrides(ctx)
		if err != nil {
			return err
		}
		for _, r := range rows {
			active[cell{r.SecurityID, r.Field}] = r
		}
		types := map[uuid.UUID]*string{}
		for i, c := range in.Changes {
			if _, ok := types[c.SecurityID]; ok {
				continue
			}
			sec, err := q.SecurityInLedger(ctx, c.SecurityID)
			if errors.Is(err, pgx.ErrNoRows) {
				items = append(items, ItemError{i, "security_id", "not a security in your ledger"})
				types[c.SecurityID] = nil
				continue
			} else if err != nil {
				return err
			}
			t := ""
			if sec.SecurityType != nil {
				t = *sec.SecurityType
			}
			types[c.SecurityID] = &t
		}
		for i, c := range in.Changes {
			if t := types[c.SecurityID]; t != nil && *t == "gic" && c.Field == classify.Type && c.Value != nil {
				items = append(items, ItemError{i, "field", "a GIC's type cannot be changed (D-26)"})
			}
		}
		if len(items) > 0 {
			slices.SortFunc(items, func(a, b ItemError) int { return a.Index - b.Index })
			return &BatchError{Items: items}
		}
		for i, c := range in.Changes {
			cur, has := active[cell{c.SecurityID, c.Field}]
			switch {
			case values[i] == nil && !has, values[i] != nil && has && cur.Value == *values[i]:
				out.Unchanged++
				continue
			case values[i] == nil:
				if _, err := q.SupersedeSecurityOverride(ctx, cur.ID); err != nil {
					return err
				}
				out.Removed++
				continue
			}
			if err := q.SupersedeActiveSecurityOverride(ctx, dbq.SupersedeActiveSecurityOverrideParams{
				SecurityID: c.SecurityID, Field: c.Field}); err != nil {
				return err
			}
			if _, err := q.InsertSecurityOverride(ctx, dbq.InsertSecurityOverrideParams{SecurityID: c.SecurityID,
				Field: c.Field, Value: *values[i], Reason: why}); err != nil {
				return err
			}
			out.Created++
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}
