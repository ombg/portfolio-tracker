package imports

// Commit of a snapshot batch (D-44): the staged lines become broker_snapshots (one per account and as-of date) with
// their snapshot_lines. Securities are placed by the same rules as activity rows (resolve). A newer snapshot of the
// same account and day supersedes the active one, which stays (NFR-3). Nothing is written to the ledger.

import (
	"encoding/json"
	"fmt"
	"sort"
	"time"

	"github.com/google/uuid"
	"github.com/shopspring/decimal"

	"github.com/ombg/portfolio-tracker/services/api/internal/db/dbq"
)

// snapshotLine mirrors the importer's staged snapshot line (import-snapshots.md, Staged line).
type snapshotLine struct {
	AccountID         uuid.UUID           `json:"account_id"`
	AsOf              string              `json:"as_of"`
	Line              string              `json:"line"`
	Security          *normSecurity       `json:"security"`
	Quantity          decimal.NullDecimal `json:"quantity"`
	Cash              decimal.NullDecimal `json:"cash"`
	Currency          string              `json:"currency"`
	BrokerPrice       decimal.NullDecimal `json:"broker_price"`
	BrokerBookValue   decimal.NullDecimal `json:"broker_book_value"`
	BrokerMarketValue decimal.NullDecimal `json:"broker_market_value"`
	ValueCurrency     *string             `json:"value_currency"`
}

type snapKey struct {
	account uuid.UUID
	asOf    time.Time
}

func (c *committer) commitSnapshot(batchID uuid.UUID) (CommitResult, error) {
	rows, err := c.q.ListRowsToCommit(c.ctx, batchID)
	if err != nil {
		return c.result, err
	}
	if len(rows) == 0 {
		return c.result, &Error{Status: 409, Code: "not_committable", Message: "no lines to commit"}
	}
	type staged struct {
		item *item
		line snapshotLine
	}
	var lines []staged
	for _, r := range rows {
		var l snapshotLine
		if err := json.Unmarshal(r.Normalized, &l); err != nil {
			return c.result, fmt.Errorf("row %d: snapshot line: %w", r.RowNo, err)
		}
		day, err := time.Parse(time.DateOnly, l.AsOf)
		if err != nil {
			return c.result, fmt.Errorf("row %d: as_of: %w", r.RowNo, err)
		}
		it := &item{rowNo: r.RowNo, raw: r.Raw, tradeDate: day,
			n: normalized{AccountID: l.AccountID, TradeDate: l.AsOf, Security: l.Security, Currency: l.Currency}}
		if l.Line == "position" && l.Security != nil {
			if err := c.resolve(it); err != nil { // the symbol is looked up on the as-of day
				return c.result, err
			}
		}
		lines = append(lines, staged{it, l})
	}
	if len(c.missing) > 0 {
		return c.result, &Error{Status: 409, Code: "unresolved_securities",
			Message: "some securities cannot be placed; choose them in the preview",
			Extra:   map[string]any{"rows": c.missing}}
	}

	// One snapshot per account and day; two lines of one security (or one currency's cash) are added together, as
	// the broker lists each lot or listing separately at times.
	type agg struct {
		qty, cash        decimal.Decimal
		price, book, mv  decimal.NullDecimal
		currency, valCur string
		row              int32
		security         *uuid.UUID
	}
	bySnap := map[snapKey][]*agg{}
	index := map[snapKey]map[string]*agg{}
	var keys []snapKey
	for _, s := range lines {
		k := snapKey{s.line.AccountID, s.item.tradeDate}
		if index[k] == nil {
			index[k] = map[string]*agg{}
			keys = append(keys, k)
		}
		id := "cash:" + s.line.Currency
		if s.item.secID != nil {
			id = s.item.secID.String()
		}
		a := index[k][id]
		if a == nil {
			a = &agg{currency: s.line.Currency, row: s.item.rowNo, security: s.item.secID}
			if s.line.ValueCurrency != nil {
				a.valCur = *s.line.ValueCurrency
			}
			index[k][id] = a
			bySnap[k] = append(bySnap[k], a)
			a.price = s.line.BrokerPrice
		}
		if s.item.secID != nil {
			a.qty = a.qty.Add(s.line.Quantity.Decimal)
			a.book = addNull(a.book, s.line.BrokerBookValue)
			a.mv = addNull(a.mv, s.line.BrokerMarketValue)
		} else {
			a.cash = a.cash.Add(s.line.Cash.Decimal)
		}
	}
	sort.Slice(keys, func(i, j int) bool {
		if !keys[i].asOf.Equal(keys[j].asOf) {
			return keys[i].asOf.Before(keys[j].asOf)
		}
		return keys[i].account.String() < keys[j].account.String()
	})
	srcFile, batch := c.srcFile, batchID
	nLines := 0
	for _, k := range keys {
		if err := c.q.SupersedeSnapshot(c.ctx, dbq.SupersedeSnapshotParams{AccountID: k.account, AsOf: k.asOf}); err != nil {
			return c.result, err
		}
		id, err := c.q.InsertSnapshot(c.ctx, dbq.InsertSnapshotParams{AccountID: k.account, AsOf: k.asOf,
			Source: "import", SourceFileID: &srcFile, ImportBatchID: &batch})
		if err != nil {
			return c.result, err
		}
		for i, a := range bySnap[k] {
			row := a.row
			p := dbq.InsertSnapshotLineParams{SnapshotID: id, LineNo: int32(i + 1), SecurityID: a.security,
				Currency: a.currency, SourceRowNo: &row}
			if a.security != nil {
				p.Quantity = decimal.NullDecimal{Decimal: a.qty, Valid: true}
				p.BrokerPrice, p.BrokerBookValue, p.BrokerMarketValue = a.price, a.book, a.mv
				if a.valCur != "" {
					vc := a.valCur
					p.ValueCurrency = &vc
				}
			} else {
				p.Cash = decimal.NullDecimal{Decimal: a.cash, Valid: true}
			}
			if err := c.q.InsertSnapshotLine(c.ctx, p); err != nil {
				return c.result, err
			}
			nLines++
		}
	}
	c.result.Snapshots, c.result.Lines = len(keys), nLines
	return c.result, nil
}

func addNull(a, b decimal.NullDecimal) decimal.NullDecimal {
	if !b.Valid {
		return a
	}
	if !a.Valid {
		return b
	}
	return decimal.NullDecimal{Decimal: a.Decimal.Add(b.Decimal), Valid: true}
}
