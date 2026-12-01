package httpapi

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/shopspring/decimal"

	"github.com/ombg/portfolio-tracker/services/api/internal/db"
	"github.com/ombg/portfolio-tracker/services/api/internal/db/dbq"
	"github.com/ombg/portfolio-tracker/services/api/internal/performance"
)

// Valuation cache (#31, D-13, D-40) on a synthetic ledger written as the owner (D-20). The daily arithmetic itself is
// tested in internal/daily against testdata/synthetic/daily_values.

func fixedNow(s string) func() time.Time {
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		panic(err)
	}
	return func() time.Time { return t }
}

type cacheHarness struct {
	*holdingsHarness
	perf *performance.Store
}

func newCacheHarness(t *testing.T) *cacheHarness {
	h := &cacheHarness{holdingsHarness: newHoldingsHarness(t)}
	h.exec("UPDATE core.recalc_market_seen SET prices_seen = '-infinity', rates_seen = '-infinity'")
	h.perf = &performance.Store{Pool: h.store.Pool, Now: fixedNow("2025-04-05T15:00:00Z")}
	return h
}

// close stores a provider close written two minutes ago (outside the market mark's 10-second overlap).
func (h *cacheHarness) close(sec uuid.UUID, day, price string) {
	h.t.Helper()
	h.exec(`INSERT INTO market.prices (security_id, kind, trade_date, observed_at, price, currency, source, fetched_at)
		VALUES ($1, 'close', $2::date, ($2::date + time '20:00') AT TIME ZONE 'UTC', $3, 'CAD', 'yahoo',
		        now() - interval '2 minutes')
		ON CONFLICT (security_id, trade_date, source) WHERE kind = 'close'
		DO UPDATE SET price = EXCLUDED.price, fetched_at = EXCLUDED.fetched_at`, sec, day, price)
}

// age moves every stored close an hour back, out of the market mark's overlap, as if written long ago.
func (h *cacheHarness) age() {
	h.t.Helper()
	h.exec("UPDATE market.prices SET fetched_at = fetched_at - interval '1 hour'")
}

func (h *cacheHarness) queue() map[uuid.UUID]string {
	h.t.Helper()
	rows, err := h.store.Pool.Query(context.Background(), "SELECT account_id, from_date::text FROM core.recalc_queue")
	if err != nil {
		h.t.Fatal(err)
	}
	out := map[uuid.UUID]string{}
	for rows.Next() {
		var id uuid.UUID
		var d string
		if err := rows.Scan(&id, &d); err != nil {
			h.t.Fatal(err)
		}
		out[id] = d
	}
	return out
}

type cachedDay struct {
	mv, cash, flow string
	flags          []string
}

// cached reads one account's cached days as the owner.
func (h *cacheHarness) cached(acct uuid.UUID) map[string]cachedDay {
	h.t.Helper()
	rows, err := h.store.Pool.Query(context.Background(), `SELECT date::text, market_value_rc::text, cash_rc::text,
		external_flow_rc::text, flags FROM core.daily_values WHERE account_id = $1 ORDER BY date`, acct)
	if err != nil {
		h.t.Fatal(err)
	}
	out := map[string]cachedDay{}
	for rows.Next() {
		var d string
		var c cachedDay
		if err := rows.Scan(&d, &c.mv, &c.cash, &c.flow, &c.flags); err != nil {
			h.t.Fatal(err)
		}
		out[d] = c
	}
	return out
}

func sameDec(a, b string) bool {
	return decimal.RequireFromString(a).Equal(decimal.RequireFromString(b))
}

func (h *cacheHarness) refresh(user uuid.UUID) int {
	h.t.Helper()
	n, err := h.perf.Refresh(context.Background(), user)
	if err != nil {
		h.t.Fatal(err)
	}
	return n
}

func TestCacheFillsFromTheLedgerAndClearsTheQueue(t *testing.T) {
	h := newCacheHarness(t)
	h.seedPortfolio()
	h.close(secS1, "2025-01-10", "20")
	h.close(secS1, "2025-02-10", "30")
	h.close(secS1, "2025-03-31", "32")

	// The ledger trigger queued every account from its first row.
	q := h.queue()
	if q[tfsa] != "2025-01-02" || q[nonr] != "2025-01-02" || q[robo] != "2025-01-02" || len(q) != 3 {
		t.Fatalf("queue after the ledger: %v", q)
	}
	if n := h.refresh(h.userA); n != 3 {
		t.Fatalf("refreshed %d accounts", n)
	}
	if q := h.queue(); len(q) != 0 {
		t.Fatalf("queue after refresh: %v", q)
	}
	days := h.cached(tfsa)
	// 2025-01-02 .. 2025-04-04 (yesterday in Toronto): 93 days.
	if len(days) != 93 {
		t.Fatalf("%d cached days for the TFSA", len(days))
	}
	if d := days["2025-01-02"]; !sameDec(d.mv, "0") || !sameDec(d.cash, "1000") || !sameDec(d.flow, "1000") {
		t.Errorf("TFSA 01-02: %+v", d)
	}
	// 01-15: 10 S1 at the 01-10 close 20, GIC 500 at principal; cash 1000 - 200 - 500.
	if d := days["2025-01-15"]; !sameDec(d.mv, "700") || !sameDec(d.cash, "300") || !sameDec(d.flow, "0") || len(d.flags) != 0 {
		t.Errorf("TFSA 01-15: %+v", d)
	}
	// 01-20: the 01-10 close is 10 days old -> stale.
	if d := days["2025-01-20"]; len(d.flags) != 1 || d.flags[0] != "stale_price" {
		t.Errorf("TFSA 01-20 flags: %v", d.flags)
	}
	if d := days["2025-04-04"]; !sameDec(d.mv, "820") {
		t.Errorf("TFSA 04-04: %+v", d)
	}
	// Positions carry their basis (NFR-2).
	var src, pdate string
	if err := h.store.Pool.QueryRow(context.Background(), `SELECT price_source, price_date::text FROM core.daily_positions
		WHERE account_id = $1 AND security_id = $2 AND date = '2025-02-11'`, tfsa, secS1).Scan(&src, &pdate); err != nil {
		t.Fatal(err)
	}
	if src != "yahoo" || pdate != "2025-02-10" {
		t.Errorf("position basis %s %s", src, pdate)
	}
}

// A recompute from the dirty day gives the same rows as rebuilding everything (D-13).
func TestCacheRecomputeEqualsFullRebuild(t *testing.T) {
	h := newCacheHarness(t)
	h.seedPortfolio()
	h.close(secS1, "2025-01-10", "20")
	h.close(secS1, "2025-03-31", "32")
	h.refresh(h.userA)

	h.tx(h.userA, nonr, "SELL", "2025-03-03", &secS1, "2", "31", "62")
	if q := h.queue(); len(q) != 1 || q[nonr] != "2025-03-03" {
		t.Fatalf("queue after a new row: %v", q)
	}
	h.refresh(h.userA)
	incremental := h.cached(nonr)

	h.exec("DELETE FROM core.daily_values")
	h.exec("DELETE FROM core.daily_positions")
	h.exec(`INSERT INTO core.recalc_queue (user_id, account_id, from_date) VALUES ($1, $2, '2025-01-01')`, h.userA, nonr)
	h.refresh(h.userA)
	full := h.cached(nonr)
	if len(full) != len(incremental) {
		t.Fatalf("%d days rebuilt, %d incremental", len(full), len(incremental))
	}
	for d, v := range full {
		w := incremental[d]
		if !sameDec(v.mv, w.mv) || !sameDec(v.cash, w.cash) || !sameDec(v.flow, w.flow) || len(v.flags) != len(w.flags) {
			t.Errorf("%s: rebuilt %+v, incremental %+v", d, v, w)
		}
	}
	if d := full["2025-03-03"]; !sameDec(d.cash, "212") {
		t.Errorf("non-registered after the sale: %+v", d)
	}
}

func TestCacheMarksOverridesMarketDataAndRollover(t *testing.T) {
	h := newCacheHarness(t)
	h.seedPortfolio()
	h.close(secS1, "2025-01-10", "20")
	h.refresh(h.userA)
	ctx := context.Background()

	// A price override queues only the accounts with that security, from its day.
	h.exec(`INSERT INTO core.price_overrides (user_id, security_id, price_date, price, currency, reason)
		VALUES ($1, $2, '2025-03-14', 40, 'CAD', 'synthetic')`, h.userA, secS1)
	q := h.queue()
	if len(q) != 3 || q[tfsa] != "2025-03-14" || q[nonr] != "2025-03-14" || q[robo] != "2025-03-14" {
		t.Fatalf("queue after a price override: %v", q)
	}
	h.refresh(h.userA)
	if d := h.cached(tfsa)["2025-03-14"]; !sameDec(d.mv, "900") { // 10 x 40 + GIC 500
		t.Errorf("TFSA with the override: %+v", d)
	}
	h.exec("UPDATE core.price_overrides SET superseded_at = now()")
	if q := h.queue(); len(q) != 3 || q[tfsa] != "2025-03-14" {
		t.Fatalf("queue after removing the override: %v", q)
	}
	h.refresh(h.userA)

	// A new close found by the market mark queues the accounts holding it, from its day; the user's other accounts
	// stay.
	other := uuid.MustParse("21000000-0000-0000-0000-000000000009")
	h.account(h.userA, other, "Synthetic Cash Only", "TFSA", "self_directed", true)
	h.tx(h.userA, other, "DEPOSIT", "2025-01-02", nil, "", "", "50")
	if err := h.perf.Tick(ctx); err != nil { // the earlier close is seen once, here
		t.Fatal(err)
	}
	h.age()
	h.close(secS1, "2025-02-03", "25")
	if err := db.AsRequestRole(ctx, h.store.Pool, func(tx pgx.Tx) error {
		n, err := dbq.New(tx).MarkMarketDirty(ctx)
		if err == nil && n != 3 {
			t.Errorf("market mark queued %d accounts", n)
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if q := h.queue(); len(q) != 3 || q[tfsa] != "2025-02-03" || q[other] != "" {
		t.Fatalf("queue after a new close: %v", q)
	}
	// Seen once: a second mark queues nothing.
	if err := h.perf.Tick(ctx); err != nil {
		t.Fatal(err)
	}
	if q := h.queue(); len(q) != 0 {
		t.Fatalf("queue after a tick: %v", q)
	}
	if d := h.cached(tfsa)["2025-02-04"]; !sameDec(d.mv, "750") {
		t.Errorf("TFSA with the new close: %+v", d)
	}

	// The day rolls over: the tick extends every account by a day.
	h.perf.Now = fixedNow("2025-04-06T15:00:00Z")
	if err := h.perf.Tick(ctx); err != nil {
		t.Fatal(err)
	}
	if _, ok := h.cached(other)["2025-04-05"]; !ok {
		t.Error("no row for the new yesterday")
	}
}

func TestCacheIsPerUser(t *testing.T) {
	h := newCacheHarness(t)
	h.seedPortfolio()
	h.secondUser()
	userB := h.userID("second@example.test")
	acctB := uuid.MustParse("21000000-0000-0000-0000-0000000000b1")
	h.account(userB, acctB, "Second TFSA", "TFSA", "self_directed", true)
	h.tx(userB, acctB, "DEPOSIT", "2025-03-01", nil, "", "", "10")

	if n := h.refresh(userB); n != 1 {
		t.Fatalf("user B refreshed %d accounts", n)
	}
	if q := h.queue(); len(q) != 3 || q[acctB] != "" {
		t.Fatalf("user B's refresh touched user A's queue: %v", q)
	}
	ctx := context.Background()
	if err := db.WithUser(ctx, h.store.Pool, userB, func(tx pgx.Tx) error {
		rows, err := dbq.New(tx).DailyValues(ctx)
		for _, r := range rows {
			if r.AccountID != acctB {
				t.Errorf("user B sees account %s", r.AccountID)
			}
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
}

func TestCacheTriggersForCorrectionsAndFXOverrides(t *testing.T) {
	h := newCacheHarness(t)
	h.seedPortfolio()
	sell := h.tx(h.userA, nonr, "SELL", "2025-03-03", &secS1, "1", "31", "31")
	h.refresh(h.userA)

	// A correction moving the row earlier queues its account from the new date.
	h.exec(`INSERT INTO core.transaction_corrections (user_id, transaction_id, field, old_value, new_value, reason)
		VALUES ($1, $2, 'trade_date', '"2025-03-03"', '"2025-02-20"', 'synthetic')`, h.userA, sell)
	if q := h.queue(); len(q) != 1 || q[nonr] != "2025-02-20" {
		t.Fatalf("queue after a correction: %v", q)
	}
	// Moving it later again still queues from the earliest date it has had.
	h.refresh(h.userA)
	h.exec(`INSERT INTO core.transaction_corrections (user_id, transaction_id, field, old_value, new_value, reason)
		VALUES ($1, $2, 'trade_date', '"2025-02-20"', '"2025-03-10"', 'synthetic')`, h.userA, sell)
	if q := h.queue(); q[nonr] != "2025-02-20" {
		t.Fatalf("queue after a second correction: %v", q)
	}
	h.refresh(h.userA)

	// An FX override queues every account of the user, from its day.
	h.exec(`INSERT INTO core.fx_overrides (user_id, base, rate_date, rate, reason)
		VALUES ($1, 'USD', '2025-03-20', 1.5, 'synthetic')`, h.userA)
	if q := h.queue(); len(q) != 3 || q[tfsa] != "2025-03-20" || q[robo] != "2025-03-20" {
		t.Fatalf("queue after an FX override: %v", q)
	}
}

// A close written just now is seen by the next mark at once, and again within the overlap (a write that committed
// late must not be missed), so a request never reads the cache without the closes it can see.
func TestCacheMarksAFreshCloseAtOnce(t *testing.T) {
	h := newCacheHarness(t)
	h.seedPortfolio()
	h.close(secS1, "2025-01-10", "20")
	ctx := context.Background()
	if err := h.perf.Tick(ctx); err != nil {
		t.Fatal(err)
	}
	h.age()
	h.exec(`INSERT INTO market.prices (security_id, kind, trade_date, observed_at, price, currency, source)
		VALUES ($1, 'close', '2025-03-03', '2025-03-03 21:00Z', 33, 'CAD', 'yahoo')`, secS1)
	mark := func() int32 {
		var n int32
		if err := db.AsRequestRole(ctx, h.store.Pool, func(tx pgx.Tx) error {
			var err error
			n, err = dbq.New(tx).MarkMarketDirty(ctx)
			return err
		}); err != nil {
			t.Fatal(err)
		}
		return n
	}
	if n := mark(); n != 3 {
		t.Fatalf("fresh close queued %d accounts", n)
	}
	if q := h.queue(); q[tfsa] != "2025-03-03" {
		t.Fatalf("queue %v", q)
	}
	h.refresh(h.userA)
	if d := h.cached(tfsa)["2025-03-03"]; !sameDec(d.mv, "830") {
		t.Errorf("TFSA with the fresh close: %+v", d)
	}
	if n := mark(); n != 3 { // still inside the overlap
		t.Errorf("second mark within the overlap queued %d", n)
	}
}
