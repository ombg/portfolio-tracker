-- Price and FX overrides (FR-5, D-39). Run in db.WithUser: RLS limits every query to the signed-in user's rows.

-- name: ListPriceOverrides :many
-- The user's price overrides, active first, newest day first; optionally one security's.
SELECT o.id, o.security_id, o.price_date, o.price, o.currency, o.reason, o.created_at, o.superseded_at,
       s.name AS security_name,
       COALESCE((SELECT ss.symbol FROM core.security_symbols ss WHERE ss.security_id = o.security_id
                 ORDER BY ss.valid_to DESC NULLS FIRST, ss.valid_from DESC NULLS LAST LIMIT 1), '')::text AS symbol
FROM core.price_overrides o
JOIN core.securities s ON s.id = o.security_id
WHERE sqlc.narg(security_id)::uuid IS NULL OR o.security_id = sqlc.narg(security_id)::uuid
ORDER BY o.superseded_at IS NOT NULL, o.price_date DESC, o.created_at DESC;

-- name: ActivePriceOverrides :many
-- Active price overrides for valuation, per security by day.
SELECT o.id, o.security_id, o.price_date, o.price, o.currency, o.reason
FROM core.price_overrides o
WHERE o.superseded_at IS NULL
ORDER BY o.security_id, o.price_date;

-- name: SupersedeActivePriceOverride :exec
-- A new override for the same security and day replaces the active one.
UPDATE core.price_overrides SET superseded_at = now()
WHERE security_id = @security_id AND price_date = @price_date AND superseded_at IS NULL;

-- name: InsertPriceOverride :one
INSERT INTO core.price_overrides (user_id, security_id, price_date, price, currency, reason)
VALUES (core.current_user_id(), @security_id, @price_date, @price, @currency, @reason)
RETURNING id, security_id, price_date, price, currency, reason, created_at, superseded_at;

-- name: SupersedePriceOverride :execrows
UPDATE core.price_overrides SET superseded_at = now() WHERE id = @id AND superseded_at IS NULL;

-- name: ListFXOverrides :many
SELECT o.id, o.base, o.quote, o.rate_date, o.rate, o.reason, o.created_at, o.superseded_at
FROM core.fx_overrides o
ORDER BY o.superseded_at IS NOT NULL, o.rate_date DESC, o.created_at DESC;

-- name: ActiveFXOverrides :many
SELECT o.id, o.base, o.rate_date, o.rate, o.reason
FROM core.fx_overrides o
WHERE o.superseded_at IS NULL AND o.quote = 'CAD'
ORDER BY o.base, o.rate_date;

-- name: SupersedeActiveFXOverride :exec
UPDATE core.fx_overrides SET superseded_at = now()
WHERE base = @base AND quote = 'CAD' AND rate_date = @rate_date AND superseded_at IS NULL;

-- name: InsertFXOverride :one
INSERT INTO core.fx_overrides (user_id, base, rate_date, rate, reason)
VALUES (core.current_user_id(), @base, @rate_date, @rate, @reason)
RETURNING id, base, quote, rate_date, rate, reason, created_at, superseded_at;

-- name: SupersedeFXOverride :execrows
UPDATE core.fx_overrides SET superseded_at = now() WHERE id = @id AND superseded_at IS NULL;

-- name: SecurityInLedger :one
-- A security the user's ledger refers to, with its type and trading currency.
SELECT s.id, s.security_type, s.trading_currency
FROM core.securities s
WHERE s.id = @id AND EXISTS (SELECT 1 FROM core.v_ledger l WHERE l.security_id = s.id);

-- name: CurrencyExists :one
SELECT EXISTS (SELECT 1 FROM core.currencies c WHERE c.code = @code)::boolean;

-- Classification overrides (FR-5, AC-13, D-42).

-- name: ListSecurityOverrides :many
-- The user's classification overrides, active first, newest first; optionally one security's.
SELECT o.id, o.security_id, o.field, o.value, o.reason, o.created_at, o.superseded_at,
       s.name AS security_name,
       COALESCE((SELECT ss.symbol FROM core.security_symbols ss WHERE ss.security_id = o.security_id
                 ORDER BY ss.valid_to DESC NULLS FIRST, ss.valid_from DESC NULLS LAST LIMIT 1), '')::text AS symbol
FROM core.security_overrides o
JOIN core.securities s ON s.id = o.security_id
WHERE sqlc.narg(security_id)::uuid IS NULL OR o.security_id = sqlc.narg(security_id)::uuid
ORDER BY o.superseded_at IS NOT NULL, o.created_at DESC;

-- name: ActiveSecurityOverrides :many
SELECT o.id, o.security_id, o.field, o.value
FROM core.security_overrides o
WHERE o.superseded_at IS NULL
ORDER BY o.security_id, o.field;

-- name: SupersedeActiveSecurityOverride :exec
-- A new override for the same security and field replaces the active one.
UPDATE core.security_overrides SET superseded_at = now()
WHERE security_id = @security_id AND field = @field AND superseded_at IS NULL;

-- name: InsertSecurityOverride :one
INSERT INTO core.security_overrides (user_id, security_id, field, value, reason)
VALUES (core.current_user_id(), @security_id, @field, @value, @reason)
RETURNING id, security_id, field, value, reason, created_at, superseded_at;

-- name: SupersedeSecurityOverride :execrows
UPDATE core.security_overrides SET superseded_at = now() WHERE id = @id AND superseded_at IS NULL;
