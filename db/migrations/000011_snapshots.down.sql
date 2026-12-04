DROP TABLE IF EXISTS core.reconciliation_acceptances;
DROP TABLE IF EXISTS core.snapshot_lines;
DROP TABLE IF EXISTS core.broker_snapshots;
ALTER TABLE core.accounts DROP COLUMN IF EXISTS reconcile_qty_tolerance, DROP COLUMN IF EXISTS reconcile_cash_tolerance;
ALTER TABLE imports.import_batches DROP COLUMN IF EXISTS kind;
