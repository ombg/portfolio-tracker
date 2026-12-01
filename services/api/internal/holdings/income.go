package holdings

// Income (FR-10, AC-9, D-41): paid income and the estimates for one scope. The arithmetic is internal/income; here
// the scope, the holdings (from the same replay as the holdings view) and the names the page shows.

import (
	"context"
	"fmt"
	"sort"
	"time"

	"github.com/google/uuid"
	"github.com/shopspring/decimal"

	"github.com/ombg/portfolio-tracker/services/api/internal/db/dbq"
	"github.com/ombg/portfolio-tracker/services/api/internal/income"
)

// IncomeReport is GET /api/income.
type IncomeReport struct {
	Scope      string     `json:"scope"`
	AsOf       string     `json:"as_of"`
	Currency   string     `json:"currency"`
	Accounts   []Account  `json:"accounts"`   // the scope's accounts, for names
	Securities []Security `json:"securities"` // every security the report names
	income.Report
}

// Today is the calendar day in America/Toronto.
func (s *Store) Today() time.Time {
	now := time.Now
	if s.Now != nil {
		now = s.Now
	}
	return dayIn(now())
}

// Income builds the income report for one scope.
func (s *Store) Income(ctx context.Context, userID uuid.UUID, sc Scope) (*IncomeReport, error) {
	var rows []dbq.IncomeLedgerRow
	var terms []dbq.IncomeSecurityTermsRow
	var events []dbq.DividendEventsOfRow
	st, err := s.load(ctx, userID, func(q *dbq.Queries) error {
		var err error
		if rows, err = q.IncomeLedger(ctx); err != nil {
			return fmt.Errorf("income ledger: %w", err)
		}
		if terms, err = q.IncomeSecurityTerms(ctx); err != nil {
			return fmt.Errorf("gic terms: %w", err)
		}
		secs, err := q.HeldSecurities(ctx)
		if err != nil {
			return fmt.Errorf("securities: %w", err)
		}
		ids := make([]uuid.UUID, 0, len(secs))
		for _, sec := range secs {
			ids = append(ids, sec.ID)
		}
		if events, err = q.DividendEventsOf(ctx, ids); err != nil { // market data is global (D-39)
			return fmt.Errorf("dividend events: %w", err)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	if sc.Kind == "account" {
		if _, ok := st.byID[sc.AccountID]; !ok {
			return nil, ErrAccountNotFound
		}
	}
	today := s.Today()
	in := income.Input{Today: today, Accounts: map[string]income.Account{}, Securities: map[string]income.Security{},
		Events: map[string][]income.Event{}, RateToCAD: st.market.rateOn,
		RateNow: func(c string) *decimal.Decimal {
			if r, ok := st.market.latestFX[c]; ok {
				return &r.Rate
			}
			return nil
		}}
	rep := &IncomeReport{Scope: sc.String(), AsOf: today.Format(time.DateOnly), Currency: "CAD", Accounts: []Account{},
		Securities: []Security{}}
	scoped := map[uuid.UUID]bool{}
	for _, a := range st.accounts {
		if st.inScope(a, sc) {
			scoped[a.ID] = true
			rep.Accounts = append(rep.Accounts, a)
			in.Accounts[a.ID.String()] = income.Account{ID: a.ID.String(), Name: a.Name, Managed: a.managed()}
		}
	}
	for id, sec := range st.securities {
		v := income.Security{ID: id.String()}
		if sec.Type != nil {
			v.Type = *sec.Type
		}
		in.Securities[id.String()] = v
	}
	for _, t := range terms {
		v := in.Securities[t.ID.String()]
		if t.GicIssuer != nil {
			v.GICIssuer = *t.GicIssuer
		}
		v.GICRate, v.GICMaturity = opt(t.GicRate), t.GicMaturity
		in.Securities[t.ID.String()] = v
	}
	named := map[uuid.UUID]bool{}
	for _, r := range rows {
		if !scoped[r.AccountID] {
			continue
		}
		row := income.Row{ID: r.ID.String(), AccountID: r.AccountID.String(), Type: r.Type, Date: r.TradeDate,
			Quantity: opt(r.Quantity), Price: opt(r.Price), Commission: r.Commission, GrossAmount: opt(r.GrossAmount),
			NetAmount: r.NetAmount, Currency: r.Currency, FXRateToCAD: opt(r.FxRateToCad),
			Withholding: opt(r.WithholdingTax)}
		if r.SecurityID != nil {
			row.SecurityID = r.SecurityID.String()
			named[*r.SecurityID] = true
		}
		if r.GroupID != nil {
			row.GroupID = r.GroupID.String()
		}
		if r.RelatedID != nil {
			row.RelatedID = r.RelatedID.String()
		}
		in.Rows = append(in.Rows, row)
	}
	for _, p := range st.result.Positions {
		acct := uuid.MustParse(p.AccountID)
		if !scoped[acct] || !p.Open() || !p.Quantity.IsPositive() {
			continue
		}
		sec := uuid.MustParse(p.SecurityID)
		h := income.Holding{AccountID: p.AccountID, SecurityID: p.SecurityID, Quantity: p.Quantity,
			BookValueCAD: p.CostCAD, PriceCurrency: "CAD"}
		if mv, _, _ := st.value(p); mv != nil {
			h.MarketValueCAD = mv
			price := mv.Div(p.Quantity) // the current price in CAD (an override included, FR-5)
			h.Price = &price
		}
		in.Holdings = append(in.Holdings, h)
		named[sec] = true
	}
	for _, e := range events {
		id := e.SecurityID.String()
		in.Events[id] = append(in.Events[id], income.Event{ExDate: e.ExDate, Amount: e.Amount, Currency: e.Currency})
	}
	// Positions by account name, then security, so the estimates and the schedule read the same every time.
	sort.SliceStable(in.Holdings, func(i, j int) bool {
		a, b := in.Holdings[i], in.Holdings[j]
		an, bn := in.Accounts[a.AccountID].Name, in.Accounts[b.AccountID].Name
		if an != bn {
			return an < bn
		}
		return label(st.securities[uuid.MustParse(a.SecurityID)]) < label(st.securities[uuid.MustParse(b.SecurityID)])
	})
	rep.Report = income.Compute(in)
	for id := range named {
		rep.Securities = append(rep.Securities, st.securities[id])
	}
	sort.Slice(rep.Securities, func(i, j int) bool { return label(rep.Securities[i]) < label(rep.Securities[j]) })
	return rep, nil
}
