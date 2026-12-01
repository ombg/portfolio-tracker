-- M4 #29: price and FX overrides (FR-5, AC-13, D-39). Owner: portfolio-api.
-- An override is one user's statement of a day's close (price) or rate to CAD (FX), with a reason. It lives in core,
-- never in market, so provider data stays intact. Overrides are never deleted: removing one sets superseded_at
-- (NFR-3), and a new override for the same security (or currency) and day supersedes the active one.

CREATE TABLE core.price_overrides (
    id            uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id       uuid NOT NULL REFERENCES core.users (id) ON DELETE RESTRICT,
    security_id   uuid NOT NULL REFERENCES core.securities (id),
    price_date    date NOT NULL,
    price         numeric(24, 8) NOT NULL CHECK (price > 0),
    currency      char(3) NOT NULL REFERENCES core.currencies (code),
    reason        text NOT NULL CHECK (btrim(reason) <> ''),
    created_at    timestamptz NOT NULL DEFAULT now(),
    superseded_at timestamptz
);

CREATE UNIQUE INDEX price_overrides_active_key ON core.price_overrides (user_id, security_id, price_date)
    WHERE superseded_at IS NULL;

CREATE TABLE core.fx_overrides (
    id            uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id       uuid NOT NULL REFERENCES core.users (id) ON DELETE RESTRICT,
    base          char(3) NOT NULL REFERENCES core.currencies (code),
    quote         char(3) NOT NULL DEFAULT 'CAD' REFERENCES core.currencies (code),
    rate_date     date NOT NULL,
    rate          numeric(24, 10) NOT NULL CHECK (rate > 0),
    reason        text NOT NULL CHECK (btrim(reason) <> ''),
    created_at    timestamptz NOT NULL DEFAULT now(),
    superseded_at timestamptz,
    CHECK (quote = 'CAD' AND base <> quote)  -- CAD is the only reporting currency until M5 (D-6, D-39)
);

CREATE UNIQUE INDEX fx_overrides_active_key ON core.fx_overrides (user_id, base, quote, rate_date)
    WHERE superseded_at IS NULL;

ALTER TABLE core.price_overrides ENABLE ROW LEVEL SECURITY;
ALTER TABLE core.price_overrides FORCE ROW LEVEL SECURITY;
CREATE POLICY owner ON core.price_overrides USING (user_id = core.current_user_id())
    WITH CHECK (user_id = core.current_user_id());

ALTER TABLE core.fx_overrides ENABLE ROW LEVEL SECURITY;
ALTER TABLE core.fx_overrides FORCE ROW LEVEL SECURITY;
CREATE POLICY owner ON core.fx_overrides USING (user_id = core.current_user_id())
    WITH CHECK (user_id = core.current_user_id());

-- Nobody deletes (NFR-3); removing an override only sets superseded_at.
GRANT SELECT, INSERT ON core.price_overrides, core.fx_overrides TO pt_app;
GRANT UPDATE (superseded_at) ON core.price_overrides, core.fx_overrides TO pt_app;
