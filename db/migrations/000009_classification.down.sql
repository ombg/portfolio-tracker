DROP FUNCTION IF EXISTS market.classify_security(uuid, text);
DROP TABLE IF EXISTS core.security_overrides;
ALTER TABLE core.securities
    ADD COLUMN asset_class      text,
    ADD COLUMN issuer_country   char(2),
    ADD COLUMN fund_domicile    char(2),
    ADD COLUMN market_cap       numeric(24, 2),
    ADD COLUMN market_cap_as_of date;
