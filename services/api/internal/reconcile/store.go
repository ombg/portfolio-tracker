package reconcile

import (
	"context"
	"errors"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/shopspring/decimal"

	"github.com/ombg/portfolio-tracker/services/api/internal/calc"
	"github.com/ombg/portfolio-tracker/services/api/internal/db"
	"github.com/ombg/portfolio-tracker/services/api/internal/db/dbq"
	"github.com/ombg/portfolio-tracker/services/api/internal/holdings"
)

var ErrNotFound = errors.New("not found")

// ValidationError names the field that is wrong; the API returns it as 422.
type ValidationError struct{ Field, Message string }

func (e *ValidationError) Error() string { return e.Field + ": " + e.Message }

type Store struct{ Pool *pgxpool.Pool }

type AccountRef struct {
	ID   uuid.UUID `json:"id"`
	Name string    `json:"name"`
}

type SecurityRef struct {
	ID     uuid.UUID `json:"id"`
	Symbol *string   `json:"symbol"`
	Name   string    `json:"name"`
}

// Summary is one snapshot with its reconciliation counts.
type Summary struct {
	ID           uuid.UUID  `json:"id"`
	Account      AccountRef `json:"account"`
	AsOf         string     `json:"as_of"`
	Source       string     `json:"source"` // import or manual
	FileName     *string    `json:"file_name"`
	ImportID     *uuid.UUID `json:"import_id"`
	Note         *string    `json:"note"`
	CreatedAt    time.Time  `json:"created_at"`
	SupersededAt *time.Time `json:"superseded_at"`
	Counts       Counts     `json:"counts"`
	// reconciled only when every line is matched or accepted at its current delta (NFR-4).
	Status string `json:"status"`
}

type AcceptanceOut struct {
	ID            uuid.UUID    `json:"id"`
	Security      *SecurityRef `json:"security"`
	Currency      string       `json:"currency"`
	AcceptedDelta string       `json:"accepted_delta"`
	Note          string       `json:"note"`
	CreatedAt     time.Time    `json:"created_at"`
	SupersededAt  *time.Time   `json:"superseded_at"`
}

type LineOut struct {
	Kind              string         `json:"kind"` // position or cash
	Security          *SecurityRef   `json:"security"`
	Currency          *string        `json:"currency"`
	Snapshot          *string        `json:"snapshot"` // null: not in the snapshot
	Ledger            string         `json:"ledger"`
	Delta             string         `json:"delta"` // ledger - snapshot
	Status            string         `json:"status"`
	Accepted          bool           `json:"accepted"`
	Acceptance        *AcceptanceOut `json:"acceptance"`
	StaleAcceptance   bool           `json:"stale_acceptance"` // accepted at another delta: unresolved again
	BrokerMarketValue *string        `json:"broker_market_value"`
	ValueCurrency     *string        `json:"value_currency"`
	SourceRowNo       *int32         `json:"source_row_no"`
}

type Detail struct {
	Summary
	Tolerances  map[string]string `json:"tolerances"`
	Lines       []LineOut         `json:"lines"`
	Acceptances []AcceptanceOut   `json:"acceptances"` // every acceptance of this snapshot, removed ones included
}

type state struct {
	rows   []dbq.ListSnapshotsRow
	lines  map[uuid.UUID][]dbq.SnapshotLinesRow
	accept map[uuid.UUID][]dbq.ListAcceptancesRow
	txs    []calc.Tx
}

func (s *Store) load(ctx context.Context, q *dbq.Queries, id *uuid.UUID) (*state, error) {
	st := &state{lines: map[uuid.UUID][]dbq.SnapshotLinesRow{}, accept: map[uuid.UUID][]dbq.ListAcceptancesRow{}}
	var err error
	if st.rows, err = q.ListSnapshots(ctx, id); err != nil {
		return nil, err
	}
	ids := make([]uuid.UUID, 0, len(st.rows))
	for _, r := range st.rows {
		ids = append(ids, r.ID)
	}
	lines, err := q.SnapshotLines(ctx, ids)
	if err != nil {
		return nil, err
	}
	for _, l := range lines {
		st.lines[l.SnapshotID] = append(st.lines[l.SnapshotID], l)
	}
	acc, err := q.ListAcceptances(ctx, ids)
	if err != nil {
		return nil, err
	}
	for _, a := range acc {
		st.accept[a.SnapshotID] = append(st.accept[a.SnapshotID], a)
	}
	ledger, err := q.LedgerForReplay(ctx)
	if err != nil {
		return nil, err
	}
	for _, r := range ledger {
		st.txs = append(st.txs, holdings.ToTx(r))
	}
	return st, nil
}

// compare replays the ledger to the snapshot's day (inclusive) and compares the snapshot's account.
func (st *state) compare(r dbq.ListSnapshotsRow) []Line {
	var upTo []calc.Tx
	for _, t := range st.txs {
		if !t.TradeDate.After(r.AsOf) {
			upTo = append(upTo, t)
		}
	}
	res := calc.Replay(upTo)
	acct := r.AccountID.String()
	l := Ledger{Quantities: map[string]decimal.Decimal{}, Cash: map[string]decimal.Decimal{}}
	for _, p := range res.Positions {
		if p.AccountID == acct {
			l.Quantities[p.SecurityID] = l.Quantities[p.SecurityID].Add(p.Quantity)
		}
	}
	for _, c := range res.Cash {
		if c.AccountID == acct {
			l.Cash[c.Currency] = c.Amount
		}
	}
	snap := Snapshot{Quantities: map[string]decimal.Decimal{}, Cash: map[string]decimal.Decimal{}}
	for _, ln := range st.lines[r.ID] {
		if ln.SecurityID != nil {
			snap.Quantities[ln.SecurityID.String()] = ln.Quantity.Decimal
		} else {
			snap.Cash[ln.Currency] = ln.Cash.Decimal
		}
	}
	acc := map[string]Acceptance{}
	for _, a := range st.accept[r.ID] {
		if a.SupersededAt != nil {
			continue
		}
		sec := ""
		if a.SecurityID != nil {
			sec = a.SecurityID.String()
		}
		acc[Key(sec, a.Currency)] = Acceptance{ID: a.ID.String(), Delta: a.AcceptedDelta, Note: a.Note}
	}
	return Compare(snap, l, Tolerances{Quantity: r.ReconcileQtyTolerance, Cash: r.ReconcileCashTolerance}, acc)
}

func summary(r dbq.ListSnapshotsRow, lines []Line) Summary {
	c := Count(lines)
	status := "reconciled"
	if c.Unresolved > 0 {
		status = "differences"
	}
	return Summary{ID: r.ID, Account: AccountRef{r.AccountID, r.AccountName}, AsOf: r.AsOf.Format(time.DateOnly),
		Source: r.Source, FileName: r.FileName, ImportID: r.ImportBatchID, Note: r.Note, CreatedAt: r.CreatedAt,
		SupersededAt: r.SupersededAt, Counts: c, Status: status}
}

// List returns every snapshot of the user, active and superseded, newest day first, each with its counts.
func (s *Store) List(ctx context.Context, userID uuid.UUID) ([]Summary, error) {
	out := []Summary{}
	err := db.WithUser(ctx, s.Pool, userID, func(tx pgx.Tx) error {
		st, err := s.load(ctx, dbq.New(tx), nil)
		if err != nil {
			return err
		}
		for _, r := range st.rows {
			out = append(out, summary(r, st.compare(r)))
		}
		return nil
	})
	return out, err
}

// Get returns one snapshot compared line by line.
func (s *Store) Get(ctx context.Context, userID, id uuid.UUID) (*Detail, error) {
	var out *Detail
	err := db.WithUser(ctx, s.Pool, userID, func(tx pgx.Tx) error {
		q := dbq.New(tx)
		st, err := s.load(ctx, q, &id)
		if err != nil {
			return err
		}
		if len(st.rows) == 0 {
			return ErrNotFound
		}
		r := st.rows[0]
		lines := st.compare(r)
		ids := []uuid.UUID{}
		for _, l := range lines {
			if l.SecurityID != "" {
				ids = append(ids, uuid.MustParse(l.SecurityID))
			}
		}
		for _, a := range st.accept[r.ID] {
			if a.SecurityID != nil {
				ids = append(ids, *a.SecurityID)
			}
		}
		refs, err := q.SecurityRefs(ctx, dbq.SecurityRefsParams{Day: &r.AsOf, Ids: ids})
		if err != nil {
			return err
		}
		byID := map[uuid.UUID]*SecurityRef{}
		for _, x := range refs {
			ref := &SecurityRef{ID: x.ID, Name: x.Name}
			if x.Symbol != "" {
				sym := x.Symbol
				ref.Symbol = &sym
			}
			byID[x.ID] = ref
		}
		src := map[string]dbq.SnapshotLinesRow{}
		for _, ln := range st.lines[r.ID] {
			sec := ""
			if ln.SecurityID != nil {
				sec = ln.SecurityID.String()
			}
			src[Key(sec, ln.Currency)] = ln
		}
		accOut := func(a dbq.ListAcceptancesRow) AcceptanceOut {
			o := AcceptanceOut{ID: a.ID, Currency: a.Currency, AcceptedDelta: a.AcceptedDelta.String(), Note: a.Note,
				CreatedAt: a.CreatedAt, SupersededAt: a.SupersededAt}
			if a.SecurityID != nil {
				o.Security = byID[*a.SecurityID]
			}
			return o
		}
		active := map[string]AcceptanceOut{}
		d := &Detail{Summary: summary(r, lines), Lines: []LineOut{}, Acceptances: []AcceptanceOut{},
			Tolerances: map[string]string{"quantity": r.ReconcileQtyTolerance.String(),
				"cash": r.ReconcileCashTolerance.String()}}
		for _, a := range st.accept[r.ID] {
			o := accOut(a)
			d.Acceptances = append(d.Acceptances, o)
			if a.SupersededAt == nil {
				active[o.ID.String()] = o
			}
		}
		for _, l := range lines {
			lo := LineOut{Kind: "cash", Ledger: l.Ledger.String(), Delta: l.Delta.String(), Status: l.Status,
				Accepted: l.Accepted, StaleAcceptance: l.Stale}
			if l.SecurityID != "" {
				lo.Kind, lo.Security = "position", byID[uuid.MustParse(l.SecurityID)]
			} else {
				c := l.Currency
				lo.Currency = &c
			}
			if l.InSnapshot {
				v := l.Snapshot.String()
				lo.Snapshot = &v
			}
			if l.Acceptance != nil {
				if a, ok := active[l.Acceptance.ID]; ok {
					lo.Acceptance = &a
				}
			}
			if ln, ok := src[Key(l.SecurityID, l.Currency)]; ok {
				lo.SourceRowNo, lo.ValueCurrency = ln.SourceRowNo, ln.ValueCurrency
				if ln.BrokerMarketValue.Valid {
					v := ln.BrokerMarketValue.Decimal.String()
					lo.BrokerMarketValue = &v
				}
			}
			d.Lines = append(d.Lines, lo)
		}
		sort.SliceStable(d.Lines, func(i, j int) bool { return lineOrder(d.Lines[i]) < lineOrder(d.Lines[j]) })
		out = d
		return nil
	})
	return out, err
}

// lineOrder: positions by symbol (unlisted ones by name), then cash by currency.
func lineOrder(l LineOut) string {
	switch {
	case l.Security == nil:
		return "2" + *l.Currency
	case l.Security.Symbol != nil:
		return "0" + *l.Security.Symbol
	}
	return "1" + l.Security.Name
}

// AcceptInput is POST /api/reconciliation/snapshots/{id}/accept: one line, by security or cash currency.
type AcceptInput struct {
	SecurityID *uuid.UUID `json:"security_id"`
	Currency   *string    `json:"currency"`
	Note       string     `json:"note"`
}

// Accept stores the user's note for a line that differs, at its current delta (FR-4); it supersedes an earlier
// acceptance of the line.
func (s *Store) Accept(ctx context.Context, userID, id uuid.UUID, in AcceptInput) (*AcceptanceOut, error) {
	note := strings.TrimSpace(in.Note)
	switch {
	case note == "":
		return nil, &ValidationError{"note", "a note is required"}
	case len([]rune(note)) > 500:
		return nil, &ValidationError{"note", "must be at most 500 characters"}
	case (in.SecurityID == nil) == (in.Currency == nil):
		return nil, &ValidationError{"security_id", "give either security_id or currency"}
	}
	var out *AcceptanceOut
	err := db.WithUser(ctx, s.Pool, userID, func(tx pgx.Tx) error {
		q := dbq.New(tx)
		st, err := s.load(ctx, q, &id)
		if err != nil {
			return err
		}
		if len(st.rows) == 0 {
			return ErrNotFound
		}
		r := st.rows[0]
		if r.SupersededAt != nil {
			return &ValidationError{"snapshot", "a newer snapshot of this account and day replaced this one"}
		}
		sec, cur := "", ""
		if in.SecurityID != nil {
			sec = in.SecurityID.String()
		} else {
			cur = strings.ToUpper(strings.TrimSpace(*in.Currency))
		}
		var line *Line
		for _, l := range st.compare(r) {
			if Key(l.SecurityID, l.Currency) == Key(sec, cur) {
				line = &l
				break
			}
		}
		switch {
		case line == nil:
			return &ValidationError{"security_id", "no such line in this reconciliation"}
		case line.Status == Matched:
			return &ValidationError{"security_id", "this line matches; there is nothing to accept"}
		}
		currency := line.Currency
		if in.SecurityID != nil {
			currency = "CAD" // a position's acceptance is in units; the column needs a currency
			for _, ln := range st.lines[r.ID] {
				if ln.SecurityID != nil && *ln.SecurityID == *in.SecurityID {
					currency = ln.Currency
				}
			}
		}
		if err := q.SupersedeActiveAcceptance(ctx, dbq.SupersedeActiveAcceptanceParams{SnapshotID: r.ID,
			SecurityID: in.SecurityID, Currency: currency}); err != nil {
			return err
		}
		a, err := q.InsertAcceptance(ctx, dbq.InsertAcceptanceParams{SnapshotID: r.ID, SecurityID: in.SecurityID,
			Currency: currency, AcceptedDelta: line.Delta, Note: note})
		if err != nil {
			return err
		}
		out = &AcceptanceOut{ID: a.ID, Currency: currency, AcceptedDelta: line.Delta.String(), Note: note,
			CreatedAt: a.CreatedAt}
		if in.SecurityID != nil {
			out.Security = &SecurityRef{ID: *in.SecurityID}
		}
		return nil
	})
	return out, err
}

// RemoveAcceptance supersedes an acceptance (NFR-3); the line is unresolved again.
func (s *Store) RemoveAcceptance(ctx context.Context, userID, id uuid.UUID) error {
	return db.WithUser(ctx, s.Pool, userID, func(tx pgx.Tx) error {
		n, err := dbq.New(tx).SupersedeAcceptance(ctx, id)
		if err == nil && n == 0 {
			return ErrNotFound
		}
		return err
	})
}
