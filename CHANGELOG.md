# Changelog

Releases are tagged `ver-x.y.z` on `main` (`CONTRIBUTING.md`). Newest first.

## ver-0.8.0 (2026-12-03)
M8 Reconciliation: AC-5 passes in the browser (Chromium, Firefox, WebKit). Broker holdings files and typed-in
statements are compared with the replayed ledger, opening positions fill history before the first export, and the
database and stored originals are backed up nightly (D-44, D-18).
- `make smoke-private` vs holdings files (#46): the sealed smoke run also recognises holdings files and an
  `opening-positions.csv`, replays each account's activity rows to its newest holdings file and prints, per numbered
  account, how many positions and cash balances match, PASS or FAIL with counts per kind of difference, and the
  error rows left out. Counts only, as before (D-20).
- Nightly backups and restore (#45, D-18): a `backup` service (on the `postgres:16` image) writes `pg_dump -Fc` and
  a copy of the stored originals to `BACKUP_DIR/YYYY-MM-DD` at `BACKUP_AT` in `BACKUP_TZ`, with a MANIFEST, kept 30
  days. `make backup` runs one now; `make restore DATE=...` stops the writing services, checks the dump against its
  MANIFEST and restores in one transaction. `make backup-test` proves a backup and restore end to end and is part
  of `make test`.
- Opening positions, manual snapshots and history checks (#43, FR-4, D-24, D-31, D-44): the opening-positions CSV is
  uploaded on Imports (batch kind `opening`) and commits TRANSFER_IN rows with origin `opening_balance`; without a
  price the cost is the day's market value, labelled estimated. A newer file for the account voids the earlier
  opening rows through corrections. Snapshots can be typed in from a statement ("Enter a snapshot",
  `POST /api/snapshots`). History checks (`history_gap_start`, `negative_holding`, `GET /api/quality`) are computed
  on request and shown as badges on the Accounts page.
- E2E for reconciliation (#47, AC-5): `ac5-reconciliation.spec.ts` with a ninth synthetic user per browser and
  `testdata/questrade/synthetic_reconciliation` (numbers worked by hand in its README): the snapshot upload and
  preview, one planted quantity difference, accepting and removing it with the history kept, the history-gap badge
  cleared by opening positions, a typed snapshot superseding the file's, and isolation between users.
- Reconciliation (#44, FR-4, D-11, D-44): holdings files are uploaded on Imports like any export and staged as a
  batch of kind `snapshot` (original kept, duplicates rejected, untracked accounts skipped, tracked accounts missing
  from the file counted as `not_in_snapshot`); commit writes `broker_snapshots` and `snapshot_lines`, never ledger
  rows, and a newer snapshot of the same account and day supersedes the older one. `internal/reconcile` replays the
  ledger to the snapshot's day and compares quantity per security and cash per currency within per-account
  tolerances. A difference is accepted with a note and holds only while the delta stays the same. The
  Reconciliation page (nav "Reconciliation") lists snapshots; the snapshot page shows the lines, accept and remove,
  and the acceptance history.
- Snapshot parsers (#42, D-44): Questrade Investment Summary (XLSX, as-of date from the file name, two cash lines
  per Balances row, cash plus market value checked against Total Equity within 0.05, else `total_mismatch`) and
  the Wealthsimple holdings report (CSV, as-of date from the footer in Toronto time, listing from the MIC). Golden
  fixtures `testdata/snapshots/questrade_summary` and `testdata/snapshots/wealthsimple_holdings`.

## ver-0.7.0 (2026-12-01)
M7 Diversification: AC-10, AC-11 and AC-13 (classification) pass in the browser (Chromium, Firefox, WebKit).
Allocation by sector, region, currency and the other dimensions, concentration, targets and drift, and
classification by hand: no metadata provider (D-42, D-43).
- Classifications by hand (#109, FR-5, D-43, Q-25): a Classifications page ("Edit classifications" on
  Diversification) lists every security of the ledger with a cell per field; changed cells are saved together as
  overrides under one reason, all or nothing (`POST /api/overrides/classification/batch`). A CSV export
  (`GET /api/classifications/csv`) can be edited in a spreadsheet and read back (`POST /api/classifications/csv`)
  into the editor for review before anything is saved; problems are listed by line. EODHD was checked as a metadata
  provider: fundamentals need a paid plan.
- E2E for diversification (#41, AC-10, AC-11, AC-13): `ac10-diversification.spec.ts` with an eighth synthetic user
  per browser and `testdata/questrade/synthetic_diversification` (numbers worked by hand in its README) on recorded
  securities with an `instrumentType`: allocation by sector, region, currency and account type, concentration, the
  unpriced position left out, classification overrides on the security page moving the allocation (original kept,
  one removed again), targets that do not add up to 100% with variances, and isolation between users.
- Allocation targets and drift (#39, FR-11, AC-10, D-42): targets per user for sector, asset class, region
  and currency (`GET /api/targets`, `PUT /api/targets/{dimension}`), applied to every scope. Each bucket shows its
  target, variance in percentage points and in CAD; targets that do not add up to 100% are flagged, never
  rescaled. A Targets editor on the Diversification page.
- Diversification (#40, FR-11, AC-10, AC-11, D-42): `internal/allocation` splits the scope's current
  market value by sector, industry, asset class, market-cap group, country, region, currency, broker, account type
  and security, with concentration (largest holding, top 10). Cash counts, margin and unpriced positions are left
  out and listed, a managed account is one line, unclassified value is its own flagged bucket.
  `GET /api/allocation?scope=` and the Diversification page (nav "Diversification") with ranked bars beside the
  figures. Golden fixture `synthetic/allocation`.
- Security classification (#38, FR-5, AC-13, D-42): `internal/classify` derives each security's type,
  sector, industry, asset class, country, region and market-cap group for the user, with its basis (override,
  provider, default) and the value without the override; unclassified fields are flagged. Market data classifies a
  security's type from the chart API's `instrumentType`. Classification overrides (`/api/overrides/classification`,
  superseded on removal, the security master untouched) and a Classification card with an override form on the
  security page. Golden cases `synthetic/classification`. The unused provider columns on securities are dropped.

## ver-0.6.0 (2026-12-01)
M6 Income: dividend, distribution and interest income with withholding tax, trailing and forward income, yields and
the upcoming payment schedule (D-41).
- E2E for income (#37, AC-9): `ac9-income.spec.ts` with a seventh synthetic user per browser and
  `testdata/questrade/synthetic_income` (numbers worked by hand in its README) on recorded payers with dividends
  (`QZIN.TO`, `ZZIN`): the paid and forward summaries, income by period, top holdings, forward income by position,
  upcoming payments, payments with withholding and one without an FX rate, and isolation between users.
- Income API and page (#36, FR-10, AC-9, D-41): `GET /api/income?scope=` reads the scope's income rows,
  the holdings replay and the provider's dividends: payments, totals, trailing 12 months, groupings, top holdings,
  return of capital, forward income per position and the upcoming schedule. The new Income page (nav "Income"):
  paid-income and forward-income summaries, net income by month, income by year, quarter or month, top income
  holdings with their share, forward income by position and upcoming payments (each labelled "estimate"; yield on
  cost as a historical personal metric), income by account and currency, payments with DRIP shares, and return of
  capital.
- Income calculations (#35, FR-10, D-41): `internal/income` derives payments (dividend, distribution,
  interest; gross, withholding, net, DRIP shares and amount; unlinked tax as withholding adjustments; return of capital
  apart), CAD amounts at the broker or Bank of Canada rate (unknown ones flagged and counted), groupings by month,
  quarter, year, account, security and currency, trailing 12 months and each security's share, and estimates from
  the provider's dividends: payments per year, forward income and yield, trailing yield, yield on cost and the
  upcoming schedule with pay dates from the user's own lag. Golden fixture `synthetic/income`.

## ver-0.5.1 (2026-12-01)
M5 Performance, completed: per-security returns on the security page.
- Per-security returns (#88, FR-9, D-4, D-40): the security page shows the time-weighted return per period (YTD,
  each year, since inception) and the money-weighted return per account and combined across the self-directed
  accounts; buys count at the start of a day, sales and income at its end. `GET /api/securities/{id}/performance`.
  Golden fixture `synthetic/security_returns`. The money-weighted period of a position closed early ends with its
  sale.

## ver-0.5.0 (2026-12-01)
M5 Performance: AC-6 and AC-7 pass in the browser (Chromium, Firefox, WebKit).
- E2E for performance (#34, AC-6, AC-7): `ac6-performance.spec.ts` with a sixth synthetic user per browser and
  `testdata/questrade/synthetic_performance` (numbers worked by hand in its README) on a recorded ETF with weekday
  closes: the dashboard's summaries, values, chart and return tables cell by cell, and isolation between users.
- Performance API and dashboard (#33, FR-9, AC-6, AC-7, D-40): `GET /api/performance` refreshes the caller's cache
  and reports all accounts, registered, non-registered and each account (managed included): value today, net
  contributions, gain, income, fees, and time-weighted and money-weighted returns for YTD, each completed year and
  since inception, each with its data quality (flags and days) or "not available" with the reason; plus a chart
  series. The new Dashboard is the landing page (nav "Dashboard"): summaries for all accounts, registered and
  non-registered, a value-over-time chart, return tables and a values table.
- Valuation cache (#31, D-13, D-40): migration 000008 with `core.daily_values`, `core.daily_positions` and
  `core.recalc_queue`. Triggers queue accounts when ledger rows, corrections or price/FX overrides are added (or an
  override removed); a worker in portfolio-api (every minute) queues accounts for new provider closes and daily rates
  and for the day rolling over, and rewrites each queued account's days from the queued date to yesterday from a
  replay of the whole ledger. Cross-user work goes through two definer functions that return only counts and user
  ids. `API_NOW` fixes portfolio-api's clock in the e2e stack. market-data keeps `fetched_at` of an unchanged close
  or rate, so the cache recomputes only for real changes.
- Return calculations (#32, part of #31, D-40): `internal/returns` (time-weighted return chained daily,
  money-weighted return by Newton-Raphson with bisection, in decimals; YTD, calendar years and since inception,
  annualised only beyond a year; flags counted per day; "not available" with a reason) and `internal/daily` (each
  account's value, cash, external flows, income and fees per day from the ledger replay, closes carried forward,
  overrides, Bank of Canada rates, trade-price fallback for securities without a price). Golden fixtures
  `synthetic/twr_flows`, `synthetic/xirr`, `synthetic/daily_values`.
- D-40 confirmed (Q-23); no open questions.

## ver-0.4.0 (2026-11-30)
M4 Market data: AC-12 and AC-13 pass in the browser (Chromium, Firefox, WebKit).
- E2E for market data (#30, AC-12, AC-13): `ac12-market-data.spec.ts` with a fifth synthetic user per browser,
  `testdata/questrade/synthetic_market` and recorded provider responses in `testdata/market/e2e` (now the e2e
  stack's fixture folder, separate from the market-data unit-test recordings): status card, valuation basis and
  timestamps, stale and unpriced lists, price and FX overrides added and removed, isolation between users.
- Price and FX overrides (#29, FR-5, AC-13, D-39): a price override (security, day, price, reason) on the security
  page and an FX override (currency, day, rate to CAD, reason) on the Market data page, which lists both with
  Remove. An override is that day's close or rate for the user only; it is the current value while it is at least
  as recent as the provider's newest, replaces the Bank of Canada rate of its day (a row's broker rate still wins)
  and values an in-kind transfer without a close. Values that use one are tagged "Override" and their basis names
  the day and reason. Removing one supersedes it (the row stays, NFR-3) and the provider value returns. A held
  security with a price override is no longer "without a price". `GET/POST /api/overrides/prices`,
  `DELETE /api/overrides/prices/{id}`, the same under `/api/overrides/fx`; migration 000007.
- Market values (#28, D-39): holdings and the security page show market value in CAD, unrealized gain and weight,
  each value with its basis on hover (price, source, time; FX rate, source, time), amber and tagged when stale; a
  position without a value says why (no price, no FX rate, missing history); GICs at principal. Totals count what
  they leave out. USD rows without a broker rate take the Bank of Canada rate of their date, and in-kind transfers
  without a value take that day's close (labelled estimated cost), so M3's unknown CAD values and costs fill in. The
  page is wider (1360 px) for the extra columns.
- Market data status (#28, FR-6, AC-12): `GET /api/market/status` and a status card on Holdings and on the new
  Market data page (nav "Market data"): Up to date, Partial, Failed, Stale, turned off, not reachable or no run yet;
  last successful refresh, market open or "Market closed - last close <date>", next refresh, and the caller's stale
  and unpriced holdings; recent runs with the caller's failed symbols only (other users' tickers never show).
- market-data runs in the stack (#27, D-3, D-39): 30-minute intraday refreshes 09:30-16:30 America/Toronto and a
  17:15 close snapshot on TSX or NYSE trading days, history backfill from each security's first trade date (also
  requested by portfolio-api after a commit), Bank of Canada rates from the first foreign-currency row, one
  `market.refresh_runs` row per run (success, partial, failed), catch-up after a restart. Migration 000006: the
  `market` tables and the `pt_market` role, which reads holdings only through `market.universe()` and
  `market.fx_start()` (no users, no quantities). Compose: an internal `backend` network for every service; only
  market-data also reaches the internet. `make e2e` runs it on recorded responses with a fixed clock.
- `.env` needs `MARKET_DB_PASSWORD` (at least 24 characters, see `.env.example`); `MARKET_DATA_PROVIDER=off` turns
  provider requests off.
- D-39 confirmed (Q-22): market data in M4.
- market-data service (`services/market-data`, #26): Yahoo chart API (latest quotes, daily history with dividends
  and splits, intraday FX) and Bank of Canada daily rates, as decimals parsed from the JSON text; Yahoo's
  split-adjusted closes turned back into the prices of the shares as held; retries with backoff; per-symbol failures
  so a run can be Partial; TSX and NYSE trading calendars and the stale rule (D-3). Tests replay recorded responses
  (`testdata/market/recorded`) without network (`make market-data-test`, part of `make test`); `make market-probe`
  checks the live providers by hand.

## ver-0.3.0 (2026-11-27)
M3 Holdings & cash: AC-8 passes in the browser (Chromium, Firefox, WebKit).
- Playwright acceptance tests for holdings (`ac8-holdings.spec.ts`, #25): AC-8 with the new synthetic export
  `testdata/questrade/synthetic_holdings` (numbers worked by hand in its README), run by a fourth user per browser:
  holdings by account and by security compared cell by cell, totals, scopes, the managed account left out of the
  combined line, the security page tracing each ledger row to its import row, and FR-1 isolation.
- Web: Holdings page (#24, FR-7, D-38) with a scope picker, "By account" and "By security" views, closed positions
  behind a toggle and totals that say what they leave out; market values read "No price" until M4. Security page
  (AC-8): the combined line, each account's position and every ledger row with a link to the import row it came
  from. Flags (missing history, FX rate missing, cost unknown) show as badges with explanations.
- Fix (calc): any row that takes a position below zero (a split delta too, not only a sale) flags
  `negative_holding` and makes its cost unknown.
- Holdings API (#23, FR-7, D-38): `GET /api/holdings?scope=…` returns positions and cash per account, a combined line
  per security (managed accounts left out and named), and totals that count what they leave out; market value is
  `null` with reason `no_price` until M4. `GET /api/securities/{id}` returns a security's symbols, positions per
  account and every ledger row with its source file and row. RLS-isolated; tested with a second user.
- D-38 confirmed (Q-21).
- Ledger replay (`services/api/internal/calc`, #22): quantity, average cost and book value per account and security
  in the book currency and in CAD, realized gain, income net of withholding, and cash per currency. Splits (ratio
  and delta), DRIP, return of capital, internal transfers, symbol changes and journals carry cost; transfers to and
  from untracked accounts are valued at the broker's market value (D-23). Unknown FX or cost and sales without
  history are flagged, never 0. Golden ledgers `synthetic/avg_cost`, `internal_transfer`, `untracked_transfer`.

## ver-0.2.0 (2026-11-27)
M2 Imports: AC-2, AC-3 and AC-4 pass in the browser (Chromium, Firefox, WebKit).
- Fix (Questrade, #58): dividend rows name TSX securities without `.TO` (plain, dot-prefixed or as units). They
  now take the TSX listing the file's trades use; a CAD symbol the file does not explain is proposed on the TSX
  for the user to confirm, never read as US. Before, these rows were silently resolved to US listings or were
  `unknown_symbol` errors. The preview names the symbol a proposal replaces.
- `make smoke-private` (#21, D-20): the parsers on the real exports in `data/`, in a container with `data/`
  read-only, no network and no database; prints only counts (rows per account and status, message codes,
  duplicates across files) with files and accounts numbered, never named. Tested on the synthetic fixtures,
  including a check that nothing from them reaches the output.
- Playwright acceptance tests for imports (`ac2-imports.spec.ts`, #20): AC-2 (both brokers' synthetic histories
  committed; each preview shows the stored original's SHA-256, and `scripts/e2e.sh` checks afterwards that every
  stored file is byte-identical to a fixture and read-only), AC-3 (unmapped actions, unknown broker codes, an invalid
  correction, untracked accounts linked and tracked, a refused commit for unknown exchanges, exclusion), AC-4 (same
  file refused, overlapping and re-uploaded files add only new rows), and FR-1 isolation. A third synthetic user per
  browser runs them.
- Fix (D-37): the old leg of a symbol change is looked up on the day before the change, so a change already in the
  security master (committed from another file or by another user) no longer refuses the commit.
- Web: the import preview shows the stored file's SHA-256; a refused commit's list drops rows once a fix changes
  their security or they are excluded.
- Web: Imports page (FR-3, #19). Upload a Questrade or Wealthsimple export (optionally for one account); preview
  every row with its status, messages and source row, filtered by status; fix an unmapped action or an unknown
  security inline (saved as a rule, D-36), exclude or include rows, track an untracked account number with a
  prefilled account form or link it to an existing account; commit after a confirmation that states how many rows
  (and how many with warnings) reach the ledger, or discard. A refused commit lists the unplaceable securities.
  Committed rows show inserted or duplicate. Import history with status and counts. Hash routes (`#/accounts`,
  `#/imports`, `#/imports/<id>`).
- D-36 and D-37 confirmed (Q-19, Q-20).
- Import commit (D-37): `POST /api/imports/{id}/commit` writes a batch into the ledger in one
  transaction with the row duplicate rule (D-8), creates missing securities (unclassified until M4), symbols and
  aliases, carries symbol changes onto the same security, groups FX/journal/split legs, links withholding to its
  dividend (also across files), and pairs internal transfers across accounts and files (D-27). Rows in the preview
  show whether they were inserted or duplicates. Migration 000005. Golden fixture `testdata/synthetic/duplicates`.
- Import API (FR-3, D-36): `POST /api/imports` streams the upload to the importer; `GET /api/imports`
  (history) and `GET /api/imports/{id}` (preview with rows, untracked accounts and `can_commit`);
  `PATCH /api/imports/{id}/rows/{row}` fixes an action or a symbol (saved as import rules for later files),
  excludes a row, or links an untracked account number to an existing account; re-parse and discard.
- importer: `POST /internal/imports/{id}/reparse` and `PATCH /internal/imports/{id}/rows/{row}`; both parsers apply
  the user's import rules. Migration 000004 adds `imports.import_rules`.
- Uploads need the header `X-Requested-With: portfolio-tracker` (CSRF, D-36); portfolio-api now gets
  `SERVICE_TOKEN` in Compose.
- Wealthsimple activities parser (CSV): every activity in `specs/import-wealthsimple.md`, description dates,
  non-resident tax linked to its dividend (single, 13-17% ratio, or pro rata to the cent), USD sub-accounts, in-kind
  transfers at market value, both name-change shapes, untracked robo accounts proposed (D-14, D-22), natural keys
  (D-8). Golden fixture in `testdata/wealthsimple/synthetic_activities`.
- Normalized rows gain `link_basis` and `allocations`; Questrade withholding links are `single`.
- Questrade activities parser (XLSX and CSV): every action in `specs/import-questrade.md`, withholding tax linked to
  its dividend, internal transfers (D-27), GICs (D-26), FX, symbol-change and journal pairs, untracked accounts
  skipped with a proposal (D-22), natural keys (D-8). Golden fixture in `testdata/questrade/synthetic_activities`.
- Spec corrections from the real format: blank-action `TAX WITHHELD` rows are withholding tax, GICs trade at 1.00,
  description dates are month first, securities-lending rows carry no symbol.
- importer service (`services/importer`, Python 3.12, FastAPI): `POST /internal/imports` stores the original file
  unchanged and content-addressed, refuses a file the user already imported (D-8, D-12), runs the broker's parser and
  stages its rows; internal network only, service token required. Parsers follow in the next changes.
- portfolio-api sets the `pt_importer` password from `IMPORTER_DB_PASSWORD` after migrating (D-35, confirmed).
- `.env` needs `IMPORTER_DB_PASSWORD` and a `SERVICE_TOKEN` of at least 32 bytes (see `.env.example`).
- `make test` also runs the importer tests (`make importer-test`); `make importer-lock` re-locks its dependencies.
- Ledger and import schema (migration 000003): securities, symbols with non-overlapping validity, aliases,
  immutable `transactions` with `transaction_corrections` and the `v_ledger` view, and the `imports` staging tables;
  forced RLS throughout and a `pt_importer` role that can write only `imports` (D-7, D-8, D-35).
- Generated Go uses `decimal.Decimal` for NUMERIC columns and `*time.Time` for nullable timestamps.

## ver-0.1.0 (2026-11-26)
M1 Foundation: AC-1 passes in the browser.
- Web app (`services/web`): sign in, accounts table, create and edit accounts (FR-2); served by Caddy, which proxies
  `/api` (the API is no longer published to the host).
- Sign-in works in Safari: Compose sends the session cookie without the Secure flag while the app is served over
  plain HTTP on 127.0.0.1 (`COOKIE_SECURE`, default `false`; set `true` behind HTTPS) (D-34). The sign-in page says
  when the browser did not keep the session cookie instead of silently showing sign-in again.
- Playwright acceptance tests: `make e2e` covers AC-1 against a throwaway stack in Chromium, Firefox and WebKit.
- `make test` also type-checks the web app.
- portfolio-api queries are generated with sqlc from `services/api/internal/db/queries` (`make generate`);
  `make test` fails when the generated code is out of date.

## ver-0.0.0 (2026-11-24)
First tagged state: specifications and the M1 back end so far. Not the M1 milestone release.
- v1 specifications in `specs/`, decisions D-1 to D-33.
- Database foundation: schemas `core`, `imports`, `market`; users, sessions, portfolios, brokers, currencies,
  accounts; forced row-level security that fails closed (D-1).
- portfolio-api: login, logout, session cookie, `GET /api/me` (D-32, D-33); accounts CRUD with brokers and
  currencies reference data (FR-2, D-14); `GET /api/health`.
- `ptctl user create` and `ptctl user set-password`.
- Docker Compose (db + api), Makefile (`up`, `down`, `test`, `migrate`).
