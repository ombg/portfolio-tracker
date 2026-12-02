-- M7 #38: security classification (FR-5, AC-13, D-9, D-10, D-42). Owner: portfolio-api.
-- No metadata provider fills sector, industry, country or market cap yet (D-42), so the unused provider columns on
-- securities go; a classification is derived per user from the security's type and listing, plus overrides.

ALTER TABLE core.securities
    DROP COLUMN asset_class,
    DROP COLUMN issuer_country,
    DROP COLUMN fund_domicile,
    DROP COLUMN market_cap,
    DROP COLUMN market_cap_as_of;

-- One user's statement of a security's classification field, with a reason. Never deleted: removing one sets
-- superseded_at (NFR-3), and a new override for the same security and field supersedes the active one. The
-- provider's value (securities.security_type) is never changed, so the original stays visible.
CREATE TABLE core.security_overrides (
    id            uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id       uuid NOT NULL REFERENCES core.users (id) ON DELETE RESTRICT,
    security_id   uuid NOT NULL REFERENCES core.securities (id),
    field         text NOT NULL
        CHECK (field IN ('type', 'sector', 'industry', 'asset_class', 'country', 'region', 'market_cap_group')),
    value         text NOT NULL CHECK (btrim(value) <> '' AND length(value) <= 100),
    reason        text NOT NULL CHECK (btrim(reason) <> ''),
    created_at    timestamptz NOT NULL DEFAULT now(),
    superseded_at timestamptz
);

CREATE UNIQUE INDEX security_overrides_active_key ON core.security_overrides (user_id, security_id, field)
    WHERE superseded_at IS NULL;

ALTER TABLE core.security_overrides ENABLE ROW LEVEL SECURITY;
ALTER TABLE core.security_overrides FORCE ROW LEVEL SECURITY;
CREATE POLICY owner ON core.security_overrides USING (user_id = core.current_user_id())
    WITH CHECK (user_id = core.current_user_id());

GRANT SELECT, INSERT ON core.security_overrides TO pt_app;
GRANT UPDATE (superseded_at) ON core.security_overrides TO pt_app;

-- market-data classifies a security the commit left unclassified (D-37) from the chart API's instrumentType. It sets
-- the type only while it is NULL and touches nothing else; pt_market still cannot read core.
CREATE FUNCTION market.classify_security(p_security_id uuid, p_type text)
RETURNS boolean
LANGUAGE sql VOLATILE SECURITY DEFINER SET search_path = pg_catalog, core
AS $$
    WITH u AS (
        UPDATE core.securities SET security_type = p_type
        WHERE id = p_security_id AND security_type IS NULL AND p_type IN ('stock', 'etf', 'fund')
        RETURNING 1
    )
    SELECT EXISTS (SELECT 1 FROM u)
$$;
REVOKE ALL ON FUNCTION market.classify_security(uuid, text) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION market.classify_security(uuid, text) TO pt_market;
