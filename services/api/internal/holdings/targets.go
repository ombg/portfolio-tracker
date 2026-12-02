package holdings

// Allocation targets (FR-11, D-42): per user, for sector, asset class, region and currency, a set of (bucket,
// target %) replaced as a whole and applied to every scope.

import (
	"context"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/shopspring/decimal"

	"github.com/ombg/portfolio-tracker/services/api/internal/allocation"
	"github.com/ombg/portfolio-tracker/services/api/internal/classify"
	"github.com/ombg/portfolio-tracker/services/api/internal/db"
	"github.com/ombg/portfolio-tracker/services/api/internal/db/dbq"
)

type TargetRow struct {
	Bucket    string          `json:"bucket"`
	TargetPct decimal.Decimal `json:"target_pct"`
	UpdatedAt *time.Time      `json:"updated_at,omitempty"`
}

// Targets is GET /api/targets: every target dimension, empty when none is set.
type Targets map[string][]TargetRow

// TargetInput is one row of PUT /api/targets/{dimension}.
type TargetInput struct {
	Bucket    string           `json:"bucket"`
	TargetPct *decimal.Decimal `json:"target_pct"`
}

var (
	hundred     = decimal.NewFromInt(100)
	currencyRe  = regexp.MustCompile(`^[A-Z]{3}$`)
	targetLists = map[string][]string{
		allocation.Sector:     classify.Sectors,
		allocation.AssetClass: append(slices.Clone(classify.AssetClasses), allocation.ManagedPortfolio),
		allocation.Region:     append(slices.Clone(classify.Regions), allocation.ManagedPortfolio),
	}
)

func invalidTarget(field, msg string) error {
	return &Error{Status: 422, Code: "validation_failed", Message: field + ": " + msg}
}

// normalizeBucket returns the bucket's canonical name for the dimension.
func normalizeBucket(dim, v string) (string, bool) {
	v = strings.TrimSpace(v)
	if dim == allocation.Currency {
		if strings.EqualFold(v, allocation.ManagedPortfolio) {
			return allocation.ManagedPortfolio, true
		}
		u := strings.ToUpper(v)
		return u, currencyRe.MatchString(u)
	}
	for _, b := range targetLists[dim] {
		if strings.EqualFold(b, v) {
			return b, true
		}
	}
	return "", false
}

func (s *Store) readTargets(ctx context.Context, q *dbq.Queries) (Targets, error) {
	out := Targets{}
	for _, d := range allocation.TargetDimensions {
		out[d] = []TargetRow{}
	}
	rows, err := q.ListTargets(ctx)
	if err != nil {
		return nil, fmt.Errorf("targets: %w", err)
	}
	for _, r := range rows {
		at := r.CreatedAt
		out[r.Dimension] = append(out[r.Dimension], TargetRow{Bucket: r.Bucket, TargetPct: r.TargetPct, UpdatedAt: &at})
	}
	return out, nil
}

// Targets returns the user's targets.
func (s *Store) Targets(ctx context.Context, userID uuid.UUID) (Targets, error) {
	var out Targets
	err := db.WithUser(ctx, s.Pool, userID, func(tx pgx.Tx) error {
		var err error
		out, err = s.readTargets(ctx, dbq.New(tx))
		return err
	})
	return out, err
}

// SetTargets replaces one dimension's targets (the old rows are superseded, never deleted: NFR-3); an empty list
// clears them. Targets need not sum to 100%: the report
// flags it (D-42).
func (s *Store) SetTargets(ctx context.Context, userID uuid.UUID, dim string, in []TargetInput) ([]TargetRow, error) {
	if !slices.Contains(allocation.TargetDimensions, dim) {
		return nil, &Error{Status: 404, Code: "not_found", Message: "targets are kept for sector, asset_class, " +
			"region and currency"}
	}
	seen := map[string]bool{}
	rows := make([]TargetRow, 0, len(in))
	for i, t := range in {
		field := fmt.Sprintf("targets[%d]", i)
		b, ok := normalizeBucket(dim, t.Bucket)
		switch {
		case !ok && dim == allocation.Currency:
			return nil, invalidTarget(field+".bucket", "must be a currency code, e.g. CAD")
		case !ok:
			return nil, invalidTarget(field+".bucket", "must be one of: "+strings.Join(targetLists[dim], ", "))
		case seen[b]:
			return nil, invalidTarget(field+".bucket", b+" is listed twice")
		case t.TargetPct == nil:
			return nil, invalidTarget(field+".target_pct", "is required")
		case t.TargetPct.IsNegative() || t.TargetPct.GreaterThan(hundred):
			return nil, invalidTarget(field+".target_pct", "must be between 0 and 100")
		case t.TargetPct.Exponent() < -4 && !t.TargetPct.Equal(t.TargetPct.Round(4)):
			return nil, invalidTarget(field+".target_pct", "at most 4 decimal places")
		}
		seen[b] = true
		rows = append(rows, TargetRow{Bucket: b, TargetPct: *t.TargetPct})
	}
	var out []TargetRow
	err := db.WithUser(ctx, s.Pool, userID, func(tx pgx.Tx) error {
		q := dbq.New(tx)
		if err := q.SupersedeTargets(ctx, dim); err != nil {
			return err
		}
		for _, r := range rows {
			if r.Bucket != allocation.ManagedPortfolio && dim == allocation.Currency {
				if ok, err := q.CurrencyExists(ctx, r.Bucket); err != nil {
					return err
				} else if !ok {
					return invalidTarget("bucket", r.Bucket+" is not a known currency")
				}
			}
			if err := q.InsertTarget(ctx, dbq.InsertTargetParams{Dimension: dim, Bucket: r.Bucket,
				TargetPct: r.TargetPct}); err != nil {
				return err
			}
		}
		all, err := s.readTargets(ctx, q)
		out = all[dim]
		return err
	})
	return out, err
}
