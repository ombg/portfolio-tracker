-- M8 #44: broker snapshots and reconciliation (FR-4, AC-5, D-11, D-22, D-44). Owner: portfolio-api.
-- A holdings file is staged by the importer as a batch of kind 'snapshot' and committed into broker_snapshots and
-- snapshot_lines; a snapshot can also be typed in (source 'manual'). A newer snapshot of the same account and day
-- supersedes the older one, which stays (NFR-3). An accepted difference keeps the delta it was accepted at, so a
-- later change of the ledger shows the line as unresolved again (NFR-4).

ALTER TABLE imports.import_batches
    ADD COLUMN kind text NOT NULL DEFAULT 'activities' CHECK (kind IN ('activities', 'snapshot'));

-- D-11: tolerances per account (default quantity 0.0001 units, cash 0.01 of the currency).
ALTER TABLE core.accounts
    ADD COLUMN reconcile_qty_tolerance  numeric(24, 8) NOT NULL DEFAULT 0.0001 CHECK (reconcile_qty_tolerance >= 0),
    ADD COLUMN reconcile_cash_tolerance numeric(24, 8) NOT NULL DEFAULT 0.01 CHECK (reconcile_cash_tolerance >= 0);
GRANT UPDATE (reconcile_qty_tolerance, reconcile_cash_tolerance) ON core.accounts TO pt_app;

CREATE TABLE core.broker_snapshots (
    id              uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id         uuid NOT NULL REFERENCES core.users (id) ON DELETE RESTRICT,
    account_id      uuid NOT NULL,
    as_of           date NOT NULL,
    source          text NOT NULL CHECK (source IN ('import', 'manual')),
    source_file_id  uuid,
    import_batch_id uuid,
    note            text CHECK (note IS NULL OR length(note) <= 500),
    created_at      timestamptz NOT NULL DEFAULT now(),
    superseded_at   timestamptz,
    FOREIGN KEY (account_id, user_id) REFERENCES core.accounts (id, user_id),
    FOREIGN KEY (source_file_id, user_id) REFERENCES imports.source_files (id, user_id),
    FOREIGN KEY (import_batch_id, user_id) REFERENCES imports.import_batches (id, user_id),
    UNIQUE (id, user_id),
    CHECK ((source = 'import') = (import_batch_id IS NOT NULL AND source_file_id IS NOT NULL))
);

CREATE UNIQUE INDEX broker_snapshots_active_key ON core.broker_snapshots (user_id, account_id, as_of)
    WHERE superseded_at IS NULL;

CREATE TABLE core.snapshot_lines (
    snapshot_id         uuid NOT NULL,
    line_no             integer NOT NULL CHECK (line_no > 0),
    user_id             uuid NOT NULL REFERENCES core.users (id) ON DELETE RESTRICT,
    security_id         uuid REFERENCES core.securities (id),
    currency            char(3) NOT NULL REFERENCES core.currencies (code),
    quantity            numeric(24, 8),
    cash                numeric(24, 8),
    broker_price        numeric(24, 8),
    broker_book_value   numeric(24, 8),
    broker_market_value numeric(24, 8),
    value_currency      char(3) REFERENCES core.currencies (code),
    source_row_no       integer CHECK (source_row_no > 0),
    PRIMARY KEY (snapshot_id, line_no),
    FOREIGN KEY (snapshot_id, user_id) REFERENCES core.broker_snapshots (id, user_id),
    -- a security line has a quantity and no cash; a cash line the reverse
    CHECK ((security_id IS NULL) = (quantity IS NULL) AND (security_id IS NULL) = (cash IS NOT NULL))
);

-- One line per security and per cash currency in a snapshot.
CREATE UNIQUE INDEX snapshot_lines_security_key ON core.snapshot_lines (snapshot_id, security_id)
    WHERE security_id IS NOT NULL;
CREATE UNIQUE INDEX snapshot_lines_cash_key ON core.snapshot_lines (snapshot_id, currency) WHERE security_id IS NULL;

CREATE TABLE core.reconciliation_acceptances (
    id             uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id        uuid NOT NULL REFERENCES core.users (id) ON DELETE RESTRICT,
    snapshot_id    uuid NOT NULL,
    security_id    uuid REFERENCES core.securities (id),  -- NULL: the cash line of currency
    currency       char(3) NOT NULL REFERENCES core.currencies (code),
    accepted_delta numeric(24, 8) NOT NULL,                 -- ledger - snapshot when accepted
    note           text NOT NULL CHECK (btrim(note) <> '' AND length(note) <= 500),
    created_at     timestamptz NOT NULL DEFAULT now(),
    superseded_at  timestamptz,
    FOREIGN KEY (snapshot_id, user_id) REFERENCES core.broker_snapshots (id, user_id)
);

CREATE UNIQUE INDEX reconciliation_acceptances_active_key
    ON core.reconciliation_acceptances (snapshot_id, COALESCE(security_id::text, currency)) WHERE superseded_at IS NULL;

ALTER TABLE core.broker_snapshots ENABLE ROW LEVEL SECURITY;
ALTER TABLE core.broker_snapshots FORCE ROW LEVEL SECURITY;
CREATE POLICY owner ON core.broker_snapshots USING (user_id = core.current_user_id())
    WITH CHECK (user_id = core.current_user_id());
ALTER TABLE core.snapshot_lines ENABLE ROW LEVEL SECURITY;
ALTER TABLE core.snapshot_lines FORCE ROW LEVEL SECURITY;
CREATE POLICY owner ON core.snapshot_lines USING (user_id = core.current_user_id())
    WITH CHECK (user_id = core.current_user_id());
ALTER TABLE core.reconciliation_acceptances ENABLE ROW LEVEL SECURITY;
ALTER TABLE core.reconciliation_acceptances FORCE ROW LEVEL SECURITY;
CREATE POLICY owner ON core.reconciliation_acceptances USING (user_id = core.current_user_id())
    WITH CHECK (user_id = core.current_user_id());

GRANT SELECT, INSERT ON core.broker_snapshots, core.snapshot_lines, core.reconciliation_acceptances TO pt_app;
GRANT UPDATE (superseded_at) ON core.broker_snapshots, core.reconciliation_acceptances TO pt_app;
