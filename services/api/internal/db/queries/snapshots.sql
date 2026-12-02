-- Broker snapshots and reconciliation (FR-4, AC-5, D-11, D-22, D-44).

-- name: SupersedeSnapshot :exec
-- A newer snapshot of the same account and day replaces the active one (kept, NFR-3).
UPDATE core.broker_snapshots SET superseded_at = now()
WHERE account_id = @account_id AND as_of = @as_of AND superseded_at IS NULL;

-- name: InsertSnapshot :one
INSERT INTO core.broker_snapshots (user_id, account_id, as_of, source, source_file_id, import_batch_id, note)
VALUES (core.current_user_id(), @account_id, @as_of, @source, sqlc.narg(source_file_id), sqlc.narg(import_batch_id),
        sqlc.narg(note))
RETURNING id;

-- name: InsertSnapshotLine :exec
INSERT INTO core.snapshot_lines (snapshot_id, line_no, user_id, security_id, currency, quantity, cash, broker_price,
                                 broker_book_value, broker_market_value, value_currency, source_row_no)
VALUES (@snapshot_id, @line_no, core.current_user_id(), sqlc.narg(security_id), @currency, sqlc.narg(quantity),
        sqlc.narg(cash), sqlc.narg(broker_price), sqlc.narg(broker_book_value), sqlc.narg(broker_market_value),
        sqlc.narg(value_currency), sqlc.narg(source_row_no));

-- name: ListSnapshots :many
-- Every snapshot of the user's accounts, active and superseded, newest day first.
SELECT s.id, s.account_id, s.as_of, s.source, s.note, s.created_at, s.superseded_at, s.import_batch_id,
       a.name AS account_name, a.reconcile_qty_tolerance, a.reconcile_cash_tolerance,
       f.original_name AS file_name
FROM core.broker_snapshots s
JOIN core.accounts a ON a.id = s.account_id
LEFT JOIN imports.source_files f ON f.id = s.source_file_id
WHERE sqlc.narg(id)::uuid IS NULL OR s.id = sqlc.narg(id)::uuid
ORDER BY s.as_of DESC, lower(a.name), s.created_at DESC;

-- name: SnapshotLines :many
SELECT l.snapshot_id, l.line_no, l.security_id, l.currency, l.quantity, l.cash, l.broker_price, l.broker_book_value,
       l.broker_market_value, l.value_currency, l.source_row_no
FROM core.snapshot_lines l
WHERE l.snapshot_id = ANY(@snapshot_ids::uuid[])
ORDER BY l.snapshot_id, l.line_no;

-- name: SecurityRefs :many
-- Name and the symbol current on a day, for the securities a reconciliation shows.
SELECT s.id, s.name,
       COALESCE((SELECT ss.symbol FROM core.security_symbols ss
                 WHERE ss.security_id = s.id AND (ss.valid_from IS NULL OR ss.valid_from <= @day)
                   AND (ss.valid_to IS NULL OR ss.valid_to > @day)
                 ORDER BY ss.valid_from DESC NULLS LAST LIMIT 1), '')::text AS symbol
FROM core.securities s
WHERE s.id = ANY(@ids::uuid[]);

-- name: ListAcceptances :many
-- Accepted differences of these snapshots, active first, newest first.
SELECT id, snapshot_id, security_id, currency, accepted_delta, note, created_at, superseded_at
FROM core.reconciliation_acceptances
WHERE snapshot_id = ANY(@snapshot_ids::uuid[])
ORDER BY superseded_at IS NOT NULL, created_at DESC;

-- name: SupersedeActiveAcceptance :exec
UPDATE core.reconciliation_acceptances SET superseded_at = now()
WHERE snapshot_id = @snapshot_id AND superseded_at IS NULL
  AND security_id IS NOT DISTINCT FROM sqlc.narg(security_id)::uuid
  AND (sqlc.narg(security_id)::uuid IS NOT NULL OR currency = @currency);

-- name: InsertAcceptance :one
INSERT INTO core.reconciliation_acceptances (user_id, snapshot_id, security_id, currency, accepted_delta, note)
VALUES (core.current_user_id(), @snapshot_id, sqlc.narg(security_id), @currency, @accepted_delta, @note)
RETURNING id, created_at;

-- name: SupersedeAcceptance :execrows
UPDATE core.reconciliation_acceptances SET superseded_at = now() WHERE id = @id AND superseded_at IS NULL;
