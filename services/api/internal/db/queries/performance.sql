-- Valuation cache and performance (D-13, D-40). Run in db.WithUser: RLS limits the queue and the cache to the
-- signed-in user's accounts. The two definer functions see every account but return only counts and user ids.

-- name: MarkMarketDirty :one
SELECT core.recalc_mark_market()::integer AS queued;

-- name: PendingUsers :many
SELECT p.user_id::uuid AS user_id FROM core.recalc_pending(sqlc.arg(through)::date) p;

-- name: LockUserRecalc :exec
-- One recompute per user at a time (the worker and a request may meet).
SELECT pg_advisory_xact_lock(hashtextextended('recalc:' || sqlc.arg(user_id)::uuid::text, 0));

-- name: QueuedAccounts :many
SELECT q.account_id, q.from_date, q.enqueued_at FROM core.recalc_queue q ORDER BY q.account_id;

-- name: DequeueAccount :exec
-- Only if nothing queued it again meanwhile (enqueued_at is the clock time of the last enqueue).
DELETE FROM core.recalc_queue WHERE account_id = @account_id AND enqueued_at = @enqueued_at;

-- name: DeleteDailyValuesFrom :exec
DELETE FROM core.daily_values WHERE account_id = @account_id AND date >= @from_date;

-- name: DeleteDailyPositionsFrom :exec
DELETE FROM core.daily_positions WHERE account_id = @account_id AND date >= @from_date;

-- name: InsertDailyValues :exec
-- Rows as a JSON array; decimals are JSON strings, so nothing passes through a float (rule 3).
INSERT INTO core.daily_values (user_id, account_id, date, market_value_rc, cash_rc, external_flow_rc, income_rc,
                               fees_rc, excluded, flags)
SELECT core.current_user_id(), u.account_id, u.day, u.mv, u.cash, u.flow, u.income, u.fees, u.excluded, u.flags
FROM jsonb_to_recordset(sqlc.arg(rows)::jsonb)
     AS u(account_id uuid, day date, mv numeric, cash numeric, flow numeric, income numeric, fees numeric,
          excluded integer, flags text[]);

-- name: InsertDailyPositions :exec
INSERT INTO core.daily_positions (user_id, account_id, security_id, date, quantity, book_currency, book_value_native,
                                  book_value_rc, price, price_currency, price_source, price_date, price_override_id,
                                  fx_rate, fx_source, fx_date, market_value_rc, flags)
SELECT core.current_user_id(), u.account_id, u.security_id, u.day, u.quantity, u.book_currency, u.book_value,
       u.book_value_rc, u.price, u.price_currency, u.price_source, u.price_date, u.price_override_id, u.fx_rate,
       u.fx_source, u.fx_date, u.market_value, u.flags
FROM jsonb_to_recordset(sqlc.arg(rows)::jsonb)
     AS u(account_id uuid, security_id uuid, day date, quantity numeric, book_currency char(3), book_value numeric,
          book_value_rc numeric, price numeric, price_currency char(3), price_source text, price_date date,
          price_override_id uuid, fx_rate numeric, fx_source text, fx_date date, market_value numeric, flags text[]);

-- name: ClosesOf :many
-- Every provider close of the given securities (market data is global; the caller passes its own ids).
SELECT p.security_id, p.trade_date, p.price, p.currency, p.source, p.observed_at
FROM market.prices p
WHERE p.kind = 'close' AND p.security_id = ANY(sqlc.arg(security_ids)::uuid[])
ORDER BY p.security_id, p.trade_date;

-- name: DailyValues :many
-- The cached days of the user's accounts, oldest first.
SELECT d.account_id, d.date, d.market_value_rc, d.cash_rc, d.external_flow_rc, d.income_rc, d.fees_rc, d.excluded,
       d.flags
FROM core.daily_values d
ORDER BY d.date, d.account_id;

-- name: DailyPositionsOf :many
-- One security's cached days in the user's accounts (per-security returns, D-40).
SELECT d.account_id, d.date, d.market_value_rc, d.flags
FROM core.daily_positions d
WHERE d.security_id = @security_id
ORDER BY d.date, d.account_id;
