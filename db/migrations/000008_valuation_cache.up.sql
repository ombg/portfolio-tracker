-- M5 #31: the daily valuation cache (D-13, D-40). Owner: portfolio-api.
-- daily_values and daily_positions are derived from the ledger and market data and can always be rebuilt, so unlike
-- the ledger (D-35) portfolio-api may delete and rewrite them. recalc_queue holds, per account, the earliest day whose
-- rows are out of date. Triggers enqueue accounts when the ledger, a correction or an override changes, so no write
-- path can forget it; new provider closes and rates, and the day rolling over, are found by core.recalc_mark_market()
-- and core.recalc_pending(), which see every user's accounts but return only user ids (like market.universe(), D-39).

CREATE TABLE core.recalc_queue (
    account_id  uuid PRIMARY KEY REFERENCES core.accounts (id),
    user_id     uuid NOT NULL REFERENCES core.users (id) ON DELETE RESTRICT,
    from_date   date NOT NULL,
    enqueued_at timestamptz NOT NULL DEFAULT clock_timestamp()
);

CREATE TABLE core.daily_values (
    user_id          uuid NOT NULL REFERENCES core.users (id) ON DELETE RESTRICT,
    account_id       uuid NOT NULL REFERENCES core.accounts (id),
    date             date NOT NULL,
    market_value_rc  numeric(24, 6) NOT NULL,  -- CAD, valued positions only
    cash_rc          numeric(24, 6) NOT NULL,
    external_flow_rc numeric(24, 6) NOT NULL,  -- + in, - out (calculations.md, Daily values)
    income_rc        numeric(24, 6) NOT NULL,
    fees_rc          numeric(24, 6) NOT NULL,
    excluded         integer NOT NULL DEFAULT 0 CHECK (excluded >= 0),  -- positions left out of market_value_rc
    flags            text[] NOT NULL DEFAULT '{}',
    computed_at      timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (account_id, date)
);

CREATE TABLE core.daily_positions (
    user_id           uuid NOT NULL REFERENCES core.users (id) ON DELETE RESTRICT,
    account_id        uuid NOT NULL REFERENCES core.accounts (id),
    security_id       uuid NOT NULL REFERENCES core.securities (id),
    date              date NOT NULL,
    quantity          numeric(24, 8) NOT NULL,
    book_currency     char(3),
    book_value_native numeric(24, 8),
    book_value_rc     numeric(24, 8),
    price             numeric(24, 8),
    price_currency    char(3),
    price_source      text,          -- yahoo | override | trade | principal
    price_date        date,
    price_override_id uuid REFERENCES core.price_overrides (id),
    fx_rate           numeric(24, 10),
    fx_source         text,          -- boc | override (rates of the day, D-6)
    fx_date           date,
    market_value_rc   numeric(24, 6), -- NULL: left out, see flags (NFR-4)
    flags             text[] NOT NULL DEFAULT '{}',
    PRIMARY KEY (account_id, security_id, date)
);

DO $$
DECLARE
    t text;
BEGIN
    FOREACH t IN ARRAY ARRAY['core.recalc_queue', 'core.daily_values', 'core.daily_positions']
    LOOP
        EXECUTE format('ALTER TABLE %s ENABLE ROW LEVEL SECURITY', t);
        EXECUTE format('ALTER TABLE %s FORCE ROW LEVEL SECURITY', t);
        EXECUTE format('CREATE POLICY owner ON %s USING (user_id = core.current_user_id()) '
                       'WITH CHECK (user_id = core.current_user_id())', t);
    END LOOP;
END
$$;

GRANT SELECT, INSERT, UPDATE, DELETE ON core.recalc_queue, core.daily_values, core.daily_positions TO pt_app;

-- ---------------------------------------------------------------------------------------------------------------
-- Marking accounts dirty. The trigger functions run as the caller, so RLS applies: a user only ever queues their own
-- accounts.

CREATE FUNCTION core.recalc_enqueue(p_user uuid, p_account uuid, p_from date) RETURNS void
LANGUAGE sql AS $$
    INSERT INTO core.recalc_queue (user_id, account_id, from_date) VALUES (p_user, p_account, p_from)
    ON CONFLICT (account_id) DO UPDATE
        SET from_date = least(core.recalc_queue.from_date, EXCLUDED.from_date), enqueued_at = clock_timestamp();
$$;
GRANT EXECUTE ON FUNCTION core.recalc_enqueue(uuid, uuid, date) TO pt_app;

-- New ledger rows: their accounts from their earliest trade date.
CREATE FUNCTION core.recalc_on_transactions() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
    PERFORM core.recalc_enqueue(n.user_id, n.account_id, min(n.trade_date))
    FROM new_rows n GROUP BY n.user_id, n.account_id;
    RETURN NULL;
END
$$;
CREATE TRIGGER recalc AFTER INSERT ON core.transactions
    REFERENCING NEW TABLE AS new_rows FOR EACH STATEMENT EXECUTE FUNCTION core.recalc_on_transactions();

-- A correction: the row's account from the earliest date the row has had (original or any corrected trade date).
CREATE FUNCTION core.recalc_on_corrections() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
    PERFORM core.recalc_enqueue(t.user_id, t.account_id, min(least(t.trade_date, d.day)))
    FROM new_rows n
    JOIN core.transactions t ON t.id = n.transaction_id
    LEFT JOIN LATERAL (
        SELECT min((c.new_value #>> '{}')::date) AS day FROM core.transaction_corrections c
        WHERE c.transaction_id = t.id AND c.field = 'trade_date' AND jsonb_typeof(c.new_value) = 'string'
    ) d ON true
    GROUP BY t.user_id, t.account_id;
    RETURN NULL;
END
$$;
CREATE TRIGGER recalc AFTER INSERT ON core.transaction_corrections
    REFERENCING NEW TABLE AS new_rows FOR EACH STATEMENT EXECUTE FUNCTION core.recalc_on_corrections();

-- A price override added or removed: the accounts with that security, from its day.
CREATE FUNCTION core.recalc_on_price_override() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
    PERFORM core.recalc_enqueue(NEW.user_id, l.account_id, NEW.price_date)
    FROM (SELECT DISTINCT v.account_id FROM core.v_ledger v
          WHERE v.user_id = NEW.user_id AND v.security_id = NEW.security_id) l;
    RETURN NULL;
END
$$;
CREATE TRIGGER recalc AFTER INSERT OR UPDATE ON core.price_overrides
    FOR EACH ROW EXECUTE FUNCTION core.recalc_on_price_override();

-- An FX override added or removed: every account of the user, from its day.
CREATE FUNCTION core.recalc_on_fx_override() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
    PERFORM core.recalc_enqueue(NEW.user_id, a.account_id, NEW.rate_date)
    FROM (SELECT DISTINCT t.account_id FROM core.transactions t WHERE t.user_id = NEW.user_id) a;
    RETURN NULL;
END
$$;
CREATE TRIGGER recalc AFTER INSERT OR UPDATE ON core.fx_overrides
    FOR EACH ROW EXECUTE FUNCTION core.recalc_on_fx_override();

-- ---------------------------------------------------------------------------------------------------------------
-- New provider data and the day rolling over. Both functions see every user's accounts (definer rights) and return
-- only how many accounts or which users have work; the work itself runs per user under RLS.

-- What the last call of recalc_mark_market() has seen. One row.
CREATE TABLE core.recalc_market_seen (
    one         boolean PRIMARY KEY DEFAULT true CHECK (one),
    prices_seen timestamptz NOT NULL DEFAULT '-infinity',
    rates_seen  timestamptz NOT NULL DEFAULT '-infinity'
);
INSERT INTO core.recalc_market_seen DEFAULT VALUES;

-- Closes and daily rates written since the last call: every account holding such a security, or with rows or
-- securities in such a currency, from the earliest new day. fetched_at is its transaction's start, so a write that
-- commits late can carry a time before the last one seen: each call looks 10 seconds further back than that (rows in
-- the overlap are queued again, which is harmless). A request therefore never reads the cache without the closes it
-- can already see. Returns the number of accounts queued.
CREATE FUNCTION core.recalc_mark_market() RETURNS integer
LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog, pg_temp
AS $$
DECLARE
    seen  core.recalc_market_seen;
    overlap interval := interval '10 seconds';
    n     integer := 0;
    m     integer;
BEGIN
    SELECT * INTO seen FROM core.recalc_market_seen FOR UPDATE;

    WITH new_closes AS (
        SELECT p.security_id, min(p.trade_date) AS day
        FROM market.prices p
        WHERE p.kind = 'close' AND p.fetched_at > seen.prices_seen - overlap
        GROUP BY p.security_id
    ), hit AS (
        SELECT t.user_id, t.account_id, min(c.day) AS day
        FROM new_closes c JOIN core.transactions t ON t.security_id = c.security_id
        GROUP BY t.user_id, t.account_id
    )
    SELECT count(*) INTO m FROM hit, LATERAL (SELECT core.recalc_enqueue(hit.user_id, hit.account_id, hit.day)) e;
    n := n + m;

    WITH new_rates AS (
        SELECT r.base, min(r.rate_date) AS day
        FROM market.fx_rates r
        WHERE r.kind = 'daily' AND r.quote = 'CAD' AND r.fetched_at > seen.rates_seen - overlap
        GROUP BY r.base
    ), hit AS (
        SELECT t.user_id, t.account_id, min(r.day) AS day
        FROM new_rates r
        JOIN core.transactions t ON t.currency = r.base
            OR t.security_id IN (SELECT s.id FROM core.securities s WHERE s.trading_currency = r.base)
        GROUP BY t.user_id, t.account_id
    )
    SELECT count(*) INTO m FROM hit, LATERAL (SELECT core.recalc_enqueue(hit.user_id, hit.account_id, hit.day)) e;
    n := n + m;

    UPDATE core.recalc_market_seen SET
        prices_seen = greatest(prices_seen, coalesce((SELECT max(fetched_at) FROM market.prices WHERE kind = 'close'),
                                                     prices_seen)),
        rates_seen = greatest(rates_seen, coalesce((SELECT max(fetched_at) FROM market.fx_rates WHERE kind = 'daily'),
                                                   rates_seen));
    RETURN n;
END
$$;
REVOKE ALL ON FUNCTION core.recalc_mark_market() FROM PUBLIC;

-- Accounts whose cache ends before `through` (yesterday) are queued from the day after; returns the users with work.
CREATE FUNCTION core.recalc_pending(through date) RETURNS TABLE (user_id uuid)
LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog, pg_temp
AS $$
BEGIN
    PERFORM core.recalc_enqueue(a.user_id, a.account_id, coalesce(v.last + 1, a.first))
    FROM (SELECT t.user_id, t.account_id, min(t.trade_date) AS first FROM core.transactions t
          GROUP BY t.user_id, t.account_id) a
    LEFT JOIN (SELECT d.account_id, max(d.date) AS last FROM core.daily_values d GROUP BY d.account_id) v
        ON v.account_id = a.account_id
    WHERE coalesce(v.last, a.first - 1) < through;
    RETURN QUERY SELECT DISTINCT q.user_id FROM core.recalc_queue q;
END
$$;
REVOKE ALL ON FUNCTION core.recalc_pending(date) FROM PUBLIC;

GRANT EXECUTE ON FUNCTION core.recalc_mark_market(), core.recalc_pending(date) TO pt_app;

CREATE INDEX prices_close_fetched ON market.prices (fetched_at) WHERE kind = 'close';
CREATE INDEX fx_daily_fetched ON market.fx_rates (fetched_at) WHERE kind = 'daily';
