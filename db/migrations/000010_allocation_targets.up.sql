-- M7 #39: allocation targets (FR-11, D-42). Owner: portfolio-api.
-- Per user, a set of (bucket, target %) per dimension, replaced as a whole and applied to every scope. Targets are
-- the user's settings, not ledger data, so a new set replaces the old rows.
CREATE TABLE core.allocation_targets (
    user_id    uuid NOT NULL REFERENCES core.users (id) ON DELETE RESTRICT,
    dimension  text NOT NULL CHECK (dimension IN ('sector', 'asset_class', 'region', 'currency')),
    bucket     text NOT NULL CHECK (btrim(bucket) <> '' AND length(bucket) <= 100),
    target_pct numeric(7, 4) NOT NULL CHECK (target_pct >= 0 AND target_pct <= 100),
    updated_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (user_id, dimension, bucket)
);

ALTER TABLE core.allocation_targets ENABLE ROW LEVEL SECURITY;
ALTER TABLE core.allocation_targets FORCE ROW LEVEL SECURITY;
CREATE POLICY owner ON core.allocation_targets USING (user_id = core.current_user_id())
    WITH CHECK (user_id = core.current_user_id());

GRANT SELECT, INSERT, DELETE ON core.allocation_targets TO pt_app;
