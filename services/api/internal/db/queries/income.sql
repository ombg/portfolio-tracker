-- name: IncomeLedger :many
-- The effective rows income reads (FR-10, D-41), in ledger order.
SELECT l.id, l.account_id, l.type, l.trade_date, l.security_id, l.quantity, l.price, l.commission, l.gross_amount,
       l.net_amount, l.currency, l.fx_rate_to_cad, l.group_id, r.id AS related_id, l.withholding_tax
FROM core.v_ledger l
LEFT JOIN core.v_ledger r ON r.id = l.related_id
WHERE l.type IN ('DIVIDEND', 'DISTRIBUTION', 'INTEREST', 'WITHHOLDING_TAX', 'RETURN_OF_CAPITAL', 'DRIP')
ORDER BY l.trade_date, l.imported_at, l.source_row_no NULLS LAST, l.id;

-- name: IncomeSecurityTerms :many
-- GIC terms of the user's securities (D-26).
SELECT s.id, s.gic_issuer, s.gic_rate, s.gic_maturity
FROM core.securities s
WHERE s.id IN (SELECT DISTINCT l.security_id FROM core.v_ledger l WHERE l.security_id IS NOT NULL)
  AND s.security_type = 'gic';

-- name: DividendEventsOf :many
-- The provider's per-share dividends of the given securities, one per ex-date (the newest fetch wins).
SELECT DISTINCT ON (d.security_id, d.ex_date) d.security_id, d.ex_date, d.amount, d.currency
FROM market.dividend_events d
WHERE d.security_id = ANY(@security_ids::uuid[])
ORDER BY d.security_id, d.ex_date, d.fetched_at DESC, d.source;
