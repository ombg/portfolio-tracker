package quality

import (
	"context"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/ombg/portfolio-tracker/services/api/internal/calc"
	"github.com/ombg/portfolio-tracker/services/api/internal/db"
	"github.com/ombg/portfolio-tracker/services/api/internal/db/dbq"
	"github.com/ombg/portfolio-tracker/services/api/internal/holdings"
)

type Store struct {
	Pool *pgxpool.Pool
	Now  func() time.Time
}

type Ref struct {
	ID     uuid.UUID `json:"id"`
	Name   string    `json:"name"`
	Symbol *string   `json:"symbol,omitempty"`
}

// IssueOut is GET /api/quality's issue.
type IssueOut struct {
	Kind             string  `json:"kind"`
	Account          Ref     `json:"account"`
	Security         *Ref    `json:"security"`
	OpenedOn         *string `json:"opened_on,omitempty"`
	FirstTransaction *string `json:"first_transaction,omitempty"`
	Days             int     `json:"days,omitempty"`
	Since            *string `json:"since,omitempty"`
	Quantity         *string `json:"quantity,omitempty"`
}

func dateStr(t *time.Time) *string {
	if t == nil {
		return nil
	}
	s := t.Format(time.DateOnly)
	return &s
}

// Issues checks the user's accounts that are not archived.
func (s *Store) Issues(ctx context.Context, userID uuid.UUID) ([]IssueOut, error) {
	out := []IssueOut{}
	err := db.WithUser(ctx, s.Pool, userID, func(tx pgx.Tx) error {
		q := dbq.New(tx)
		accts, err := q.ListAccounts(ctx, false)
		if err != nil {
			return err
		}
		names := map[string]Ref{}
		var accounts []Account
		for _, a := range accts {
			names[a.CoreAccount.ID.String()] = Ref{ID: a.CoreAccount.ID, Name: a.CoreAccount.Name}
			accounts = append(accounts, Account{ID: a.CoreAccount.ID.String(), OpenedOn: a.CoreAccount.OpenedOn})
		}
		rows, err := q.LedgerForReplay(ctx)
		if err != nil {
			return err
		}
		txs := make([]calc.Tx, 0, len(rows))
		for _, r := range rows {
			txs = append(txs, holdings.ToTx(r))
		}
		issues := Check(accounts, txs)
		var ids []uuid.UUID
		for _, i := range issues {
			if i.Security != "" {
				ids = append(ids, uuid.MustParse(i.Security))
			}
		}
		now := time.Now()
		if s.Now != nil {
			now = s.Now()
		}
		refs, err := q.SecurityRefs(ctx, dbq.SecurityRefsParams{Day: &now, Ids: ids})
		if err != nil {
			return err
		}
		secs := map[string]*Ref{}
		for _, r := range refs {
			ref := &Ref{ID: r.ID, Name: r.Name}
			if r.Symbol != "" {
				sym := r.Symbol
				ref.Symbol = &sym
			}
			secs[r.ID.String()] = ref
		}
		for _, i := range issues {
			o := IssueOut{Kind: i.Kind, Account: names[i.AccountID], OpenedOn: dateStr(i.OpenedOn),
				FirstTransaction: dateStr(i.FirstTransaction), Days: i.Days, Since: dateStr(i.Since)}
			if i.Security != "" {
				o.Security = secs[i.Security]
				q := i.Quantity
				o.Quantity = &q
			}
			out = append(out, o)
		}
		return nil
	})
	return out, err
}
