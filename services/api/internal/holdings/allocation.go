package holdings

// Diversification (FR-11, AC-10, AC-11, D-42): the scope's current market value per bucket of each dimension. The
// arithmetic is internal/allocation; here the scope, the positions and cash from the same replay as the holdings
// view, and each security's classification for the user (internal/classify).

import (
	"context"
	"sort"
	"time"

	"github.com/google/uuid"

	"github.com/ombg/portfolio-tracker/services/api/internal/allocation"
	"github.com/ombg/portfolio-tracker/services/api/internal/classify"
	"github.com/ombg/portfolio-tracker/services/api/internal/db/dbq"
)

// AllocationReport is GET /api/allocation.
type AllocationReport struct {
	Scope      string     `json:"scope"`
	AsOf       string     `json:"as_of"`
	Currency   string     `json:"currency"`
	Accounts   []Account  `json:"accounts"`
	Securities []Security `json:"securities"` // every security the report names
	allocation.Report
}

// Allocation builds the diversification report for one scope.
func (s *Store) Allocation(ctx context.Context, userID uuid.UUID, sc Scope) (*AllocationReport, error) {
	var targets Targets
	st, err := s.load(ctx, userID, func(q *dbq.Queries) error {
		var err error
		targets, err = s.readTargets(ctx, q)
		return err
	})
	if err != nil {
		return nil, err
	}
	if sc.Kind == "account" {
		if _, ok := st.byID[sc.AccountID]; !ok {
			return nil, ErrAccountNotFound
		}
	}
	rep := &AllocationReport{Scope: sc.String(), AsOf: s.Today().Format(time.DateOnly), Currency: "CAD",
		Accounts: []Account{}, Securities: []Security{}}
	in := allocation.Input{Targets: map[string][]allocation.Target{}}
	for dim, rows := range targets {
		for _, t := range rows {
			in.Targets[dim] = append(in.Targets[dim], allocation.Target{Bucket: t.Bucket, Pct: t.TargetPct})
		}
	}
	scoped := map[string]bool{}
	for _, a := range st.accounts {
		if !st.inScope(a, sc) {
			continue
		}
		scoped[a.ID.String()] = true
		rep.Accounts = append(rep.Accounts, a)
		in.Accounts = append(in.Accounts, allocation.Account{ID: a.ID.String(), Name: a.Name, Type: a.Type,
			Broker: a.Broker.Name, Managed: a.managed()})
	}
	named := map[uuid.UUID]bool{}
	for _, p := range st.result.Positions {
		if !scoped[p.AccountID] || !p.Open() || !p.Quantity.IsPositive() {
			continue
		}
		id := uuid.MustParse(p.SecurityID)
		sec := st.securities[id]
		c := st.classification(id)
		pos := allocation.Position{AccountID: p.AccountID, SecurityID: p.SecurityID, Label: short(sec),
			TradingCurrency: sec.TradingCurrency, Classification: map[string]*string{}}
		for _, f := range []string{classify.Sector, classify.Industry, classify.AssetClass, classify.MarketCapGroup,
			classify.Country, classify.Region} {
			pos.Classification[f] = c.Get(f).Value
		}
		pos.Value, _, _ = st.value(p)
		in.Positions = append(in.Positions, pos)
		named[id] = true
	}
	// Positions by account name, then security, so ties and the excluded list read the same every time.
	name := func(id string) string { return st.byID[uuid.MustParse(id)].Name }
	sort.SliceStable(in.Positions, func(i, j int) bool {
		a, b := in.Positions[i], in.Positions[j]
		if name(a.AccountID) != name(b.AccountID) {
			return name(a.AccountID) < name(b.AccountID)
		}
		return a.Label < b.Label
	})
	for _, c := range st.result.Cash {
		if !scoped[c.AccountID] {
			continue
		}
		cash := allocation.Cash{AccountID: c.AccountID, Currency: c.Currency, Amount: c.Amount}
		if r, ok := st.market.latestFX[c.Currency]; ok {
			rate := r.Rate
			cash.Rate = &rate
		}
		in.Cash = append(in.Cash, cash)
	}
	sort.SliceStable(in.Cash, func(i, j int) bool {
		a, b := in.Cash[i], in.Cash[j]
		if name(a.AccountID) != name(b.AccountID) {
			return name(a.AccountID) < name(b.AccountID)
		}
		return a.Currency < b.Currency
	})
	rep.Report = allocation.Compute(in)
	for id := range named {
		rep.Securities = append(rep.Securities, st.securities[id])
	}
	sort.Slice(rep.Securities, func(i, j int) bool { return label(rep.Securities[i]) < label(rep.Securities[j]) })
	return rep, nil
}

// short is a security's symbol, else its name (a GIC).
func short(s Security) string {
	if s.Symbol != nil {
		return *s.Symbol
	}
	return s.Name
}
