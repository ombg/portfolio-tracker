package holdings

import (
	"cmp"
	"context"
	"slices"
	"strings"

	"github.com/google/uuid"

	"github.com/ombg/portfolio-tracker/services/api/internal/classify"
)

// SecurityClassification is one row of the bulk classification editor (D-43): a security of the user's ledger, held
// now or before, and every field's value with its basis.
type SecurityClassification struct {
	Security       Security                `json:"security"`
	Classification classify.Classification `json:"classification"`
}

// Classifications lists every security of the user's ledger with its classification, by symbol (unlisted last),
// then name.
func (s *Store) Classifications(ctx context.Context, userID uuid.UUID) ([]SecurityClassification, error) {
	st, err := s.load(ctx, userID, nil)
	if err != nil {
		return nil, err
	}
	out := make([]SecurityClassification, 0, len(st.securities))
	for id, sec := range st.securities {
		out = append(out, SecurityClassification{Security: sec, Classification: st.classification(id)})
	}
	slices.SortFunc(out, func(a, b SecurityClassification) int {
		sa, sb := a.Security.Symbol, b.Security.Symbol
		switch {
		case sa == nil && sb != nil:
			return 1
		case sa != nil && sb == nil:
			return -1
		case sa != nil && sb != nil && *sa != *sb:
			return strings.Compare(*sa, *sb)
		}
		return cmp.Or(strings.Compare(a.Security.Name, b.Security.Name), strings.Compare(a.Security.ID.String(), b.Security.ID.String()))
	})
	return out, nil
}

// ClassificationRows are the same rows for the CSV export and the reading of an edited file (D-43).
func ClassificationRows(list []SecurityClassification) []classify.Row {
	rows := make([]classify.Row, 0, len(list))
	for _, sc := range list {
		r := classify.Row{SecurityID: sc.Security.ID.String(), Name: sc.Security.Name, C: sc.Classification}
		if sc.Security.Symbol != nil {
			r.Symbol = *sc.Security.Symbol
		}
		if sc.Security.Exchange != nil {
			r.Exchange = *sc.Security.Exchange
		}
		rows = append(rows, r)
	}
	return rows
}
