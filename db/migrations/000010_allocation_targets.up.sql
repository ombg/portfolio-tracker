-- M7 #39: allocation targets (FR-11, D-42). Owner: portfolio-api.
-- Per user, a set of (bucket, target %) per dimension, applied to every scope. Saving a dimension's set supersedes
-- its active rows and inserts the new ones; nothing is deleted (NFR-3), so earlier targets stay readable.
CREATE TABLE core.allocation_targets (
    id            uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id       uuid NOT NULL REFERENCES core.users (id) ON DELETE RESTRICT,
    dimension     text NOT NULL CHECK (dimension IN ('sector', 'asset_class', 'region', 'currency')),
    bucket        text NOT NULL CHECK (btrim(bucket) <> '' AND length(bucket) <= 100),
    target_pct    numeric(7, 4) NOT NULL CHECK (target_pct >= 0 AND target_pct <= 100),
    created_at    timestamptz NOT NULL DEFAULT now(),
    superseded_at timestamptz
);

CREATE UNIQUE INDEX allocation_targets_active_key ON core.allocation_targets (user_id, dimension, bucket)
    WHERE superseded_at IS NULL;

ALTER TABLE core.allocation_targets ENABLE ROW LEVEL SECURITY;
ALTER TABLE core.allocation_targets FORCE ROW LEVEL SECURITY;
CREATE POLICY owner ON core.allocation_targets USING (user_id = core.current_user_id())
    WITH CHECK (user_id = core.current_user_id());

GRANT SELECT, INSERT ON core.allocation_targets TO pt_app;
GRANT UPDATE (superseded_at) ON core.allocation_targets TO pt_app;
