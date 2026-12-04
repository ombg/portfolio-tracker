# Testing

Purpose: prove the numbers are right, not just that screens render (PRD amendment 10). Decisions: D-20.

## Principles
1. **Spec first, fixture first.** Before a feature is coded, its expected results are written down as a fixture
   (input files + expected JSON), checked by hand or in a spreadsheet. The code is done when it reproduces them.
2. **Synthetic data in the repo, real data never.** Fixtures use invented accounts, dates and amounts in the
   brokers' real formats (D-20). Real exports in `data/` are only used by the private smoke test, which runs
   locally and prints counts, never values.
3. **Deterministic.** No live network in tests: market-data providers are replaced by recorded responses; "today"
   and the refresh clock are injected.
4. **Exact money.** Assertions compare decimals exactly (or to a stated tolerance such as 1e-6 for returns).

## Layers

| Layer | Tool | What it proves | Runs |
| --- | --- | --- | --- |
| Parser tests | pytest | every row type in each broker format maps to the expected normalized row, warnings and errors included | `make test`, every commit |
| Calculation tests | Go `testing`, table-driven | quantity, average cost, realized gain, cash, TWR, XIRR, income, allocation on golden ledgers | `make test` |
| Database tests | Go + testcontainers (Postgres in Docker) | migrations apply; RLS: user B never reads user A's rows through any query or endpoint; ledger immutability | `make test` |
| API tests | Go `httptest` against a real Postgres | endpoints, auth, scopes, error and "data-quality" responses; import routes against a recording fake importer (streamed upload, upload CSRF header, refusals passed on, 404 for another user's batch) | `make test` |
| Importer service tests | pytest in Docker against a throwaway migrated Postgres (`scripts/importer-test.sh`), as `pt_importer` | upload flow: originals stored unchanged, file duplicates (D-8), per-user isolation, error codes, refusal to run as a role that bypasses RLS; preview corrections with the real parsers: action and symbol rules, exclusion, re-parse after a new account, rules per user (D-36) | `make test` |
| market-data tests | pytest with recorded HTTP responses (`testdata/market/recorded`) and a throwaway migrated Postgres, on the internal network only | Yahoo / Bank of Canada parsing as decimals, split-adjusted history undone, retries, partial failures, not-found symbols, TSX/NYSE holidays, stale detection, only symbols and dates in requests; refresh slots; intraday, close and backfill runs as `pt_market` (partial runs, upserts, only missing history fetched, pruning), catch-up, the internal API and the off switch | `make test` (`make market-data-test`) |
| End-to-end | Playwright against `docker compose` | the 13 PRD acceptance criteria, clicked through in a browser with synthetic users and files | `make e2e`, before each milestone is closed |
| Type check | `tsc` | the web app and Playwright tests compile | `make test` |
| Backup and restore | `make backup-test` (`scripts/backup-test.sh`, in `make test`) | D-18: a backup of a throwaway stack with synthetic rows and an original, retention (a 30-day-old folder removed, other names kept), the data changed, a damaged dump refused, the restore bringing back exactly the backup's rows and files (counts and checksums), migrations still current | every change, in `make test` |
| Private smoke test | `make smoke-private` (local only) | real exports in `data/` parse without crashing, with counts per account and status, and the replayed ledger against each account's newest holdings file (counts and PASS/FAIL only) | on Oliver's machine, on demand |

## Golden fixtures (`testdata/`)

| Fixture | Exercises |
| --- | --- |
| questrade/synthetic_activities | every action code in the mapping table, internal symbol codes (saved, proposed, unknown), TSX dividends without `.TO` (plain, dot-prefixed, units, proposed by name and by ticker), FX pair and unpaired leg, GIC round trip, journal and symbol-change pairs, withholding linked to its dividend, internal and external transfers, untracked account skipped, CSV and XLSX identical, two overlapping files with equal natural keys |
| wealthsimple/synthetic_activities | multi-account file, executed/received/effective date rules, FX rate in description, NRT linking (single, ratio, pro rata to the cent, TSX excluded, unlinked), USD sub-account, fee refund and reversal pair, in-kind transfer value, SUBDIVISION delta, NAME_CHANGE symbol change and split legs, robo detection, overlapping file with equal natural keys |
| questrade/synthetic_holdings | AC-8 end to end: one TSX security in a TFSA (partial sale, dividend without `.TO`), an FHSA and a managed RRSP, a USD buy without a broker rate; expected holdings in its README |
| market/e2e | the e2e fixture provider (D-39): recorded Yahoo and Bank of Canada responses for `questrade/synthetic_market`, separate from the unit-test recordings: a fresh, a stale and an unknown TSX symbol, a USD stock and BoC rates for its trade date and the fixed clock; for `questrade/synthetic_performance` an ETF with a close on every weekday 2024-01-02 to 2025-11-27 in three steps |
| questrade/synthetic_performance | AC-6, AC-7 (D-40): a TFSA and a margin account, deposits, buys, a withdrawal -> values, net contributions, TWR and money-weighted returns per scope and period, worked by hand in its README |
| questrade/synthetic_income | AC-9 end to end (user G): a CAD quarterly payer in a TFSA and a USD payer with withholding in a margin account, one USD payment without a Bank of Canada rate; expected income, yields and schedule in its README |
| questrade/synthetic_diversification | AC-10, AC-11, AC-13 classification end to end (user H): an ETF and a bank stock on the TSX, a US stock, a position without a price, CAD and USD cash; expected allocation, overrides and targets in its README |
| questrade/synthetic_reconciliation | AC-5 end to end (user I, D-44): an activity export of one TFSA, the broker's Investment Summary of the same day with one planted quantity difference, and an opening-positions CSV that closes the account's history gap; expected lines and results in its README |
| market/recorded | provider responses for synthetic symbols in Yahoo and Bank of Canada formats: a split and a dividend to undo, a day without a trade, a missing BoC day, a 503 outage, an unknown symbol |
| snapshots/questrade_summary, snapshots/wealthsimple_holdings | D-44: Balances/Positions parsing (two cash lines per Balances row, `.UN` units, fractional quantity), the totals check (`total_mismatch` planted in RESP CAD), footer as-of crossing midnight into Toronto's next day, MIC listings, an unknown listing, untracked accounts skipped, a row without an account number |
| synthetic/duplicates | commit (D-8, D-28, D-37): overlapping re-import, two legitimate identical trades, a third copy that is new, withholding linked through a duplicate dividend, an FX pair, a re-import where every row is a duplicate |
| synthetic/avg_cost | buys, partial sell, DRIP, split as ratio and as delta, return of capital, USD with and without a broker rate, same-day buy and sell -> qty, avg cost, realized gain, income, cash |
| synthetic/twr_flows | deposits/withdrawals mid-period, a full withdrawal (skipped day), a year boundary, a stale day, a two-year history -> TWR and money-weighted return per period (YTD, calendar year, since inception, annualised) to 1e-6, flags with day counts (D-40) |
| synthetic/daily_values | two accounts over eight days: closes carried over a weekend and a missing close, a price override winning its day, USD at Bank of Canada rates, an internal transfer whose flows cancel, a withdrawal, a fee, a dividend, an untracked transfer in at the broker's value valued at its trade price -> daily market value, cash, flows, income, fees, flags and position bases; a recompute from any day equals the full one (D-13, D-40) |
| synthetic/internal_transfer | in-kind and cash transfer between two tracked accounts (D-27), receiving leg dated first -> cost carried (M3); all-accounts TWR unchanged, subtotals see flows (M5) |
| synthetic/untracked_transfer | in-kind out and back in from an untracked account -> flows at market value, new average cost (D-23); a transfer in without a value -> cost unknown (D-38) |
| synthetic/security_returns | per-security returns (D-4, D-40): a buy with commission, a dividend, a partial sale, the rest sold below the day's close, a second account holding -> TWR and money-weighted per account and combined |
| synthetic/income | income (FR-10, D-41): three accounts (one managed), quarterly CAD and USD dividends with linked withholding and an unlinked rebate, an ETF's monthly payments with a DRIP and a return of capital, GIC and cash interest, EUR interest without a rate, a payer that stopped -> payments, groupings, trailing 12 months, shares, forward income, yields and the estimated schedule |
| synthetic/classification | classification (D-42): eleven securities (ETF, stock, unclassified, GIC, cash equivalent; overrides of type, sector, asset class, country, region, market-cap group) -> each field's value, basis and value without the override |
| synthetic/allocation | diversification (FR-11, D-42): four accounts at two brokers (one managed), a security held in two accounts, an unclassified stock, a user-classified stock, a bond ETF, a GIC, unpriced positions, CAD and USD cash, margin, EUR cash without a rate, sector targets summing to 95% and region targets -> every dimension's buckets and shares, targets and variances, concentration and what is left out |
| synthetic/xirr | textbook cash flows with known IRR (the spreadsheet documentation's XIRR example), a loss, same-day flows summed; one flow or one sign -> not available (D-5) |
| synthetic/duplicates | re-import overlap and two legitimate identical trades (D-8) |
| synthetic/stale_data | missing price/FX -> flags, no zeros |
| synthetic/history_gap | D-24 (`internal/quality`): sale before any buy, a first transaction 74 days after opening -> negative_holding, history_gap_start; 31 days is no gap; fixed by its opening-positions rows (no issue left) |
| opening_positions | D-24, D-31, D-44 (importer): a position at a price, one without (estimated_cost), cash, an untracked account, an unknown exchange, a bad date, an unknown kind, a blank line |

Each fixture folder holds `input/` files and `expected/*.json`. A failing test prints the first differing field.

## End-to-end runs
`make e2e` runs `scripts/e2e.sh`: it starts a separate Compose project (`pt-e2e`, port 8090, own volumes) with
random secrets and `docker-compose.e2e.yml` (market-data on recorded responses with a fixed clock, no network), creates six synthetic users per browser with `ptctl` (A and B for accounts and isolation, C for
imports, D for holdings, E for market data, F for performance), runs Playwright in Chromium, Firefox and
WebKit (Safari's engine, D-34) from `services/web/e2e`, and removes the stack and its volumes afterwards, also on
failure. Row checks compare every table cell exactly so one
column cannot hide a wrong value in another. Covered so far: AC-1 (`ac1-accounts.spec.ts`), plus FR-1 isolation and
FR-2 edit, close and archive, and the message shown when the browser drops the session cookie; AC-2, AC-3 and AC-4
(`ac2-imports.spec.ts`) with the synthetic Questrade and Wealthsimple activity fixtures, run by a third user per
browser: upload, review, fixes saved as rules, untracked accounts linked or tracked, a commit refused for unknown
exchanges, commit, the same file refused, overlapping and re-uploaded files adding only new rows, discard, and
another user seeing none of it; AC-8 (`ac8-holdings.spec.ts`) with `questrade/synthetic_holdings` for user D:
holdings by account and by security cell by cell, totals that count what they leave out, "No price" and
"Unknown" instead of 0, the managed account labelled and left out of the combined line, scopes, the security page
with each ledger row linking to its import row, and another user seeing none of it; AC-12 and AC-13 (price, FX)
(`ac12-market-data.spec.ts`) with `questrade/synthetic_market` for user E and `market/e2e` at the fixed clock
(browser zone and locale pinned to America/Toronto, en-US): the status card (Partial, last successful refresh, market
closed with the last close, nothing scheduled, stale and unpriced counts), market values cell by cell with the basis
of each (price, source and time; FX rate and source), the stale value tagged, the Market data page's stale and
unpriced lists, the Bank of Canada rate on a USD ledger row; a price override valuing the unknown security (values,
weights, basis with the reason, the status turning Stale) and its removal (row kept as removed, "No price" and
Partial again); an FX override changing the current value but not the trade-date rate, and its removal; another
user seeing none of the overrides; AC-6 and AC-7 (`ac6-performance.spec.ts`) with `questrade/synthetic_performance`
for user F (a TFSA since 2024, a margin account since 2025, one ETF with weekday closes in `market/e2e`): the
dashboard as the landing page, the all-accounts, registered and non-registered summaries (value, net contributions,
gain, TWR YTD and since inception annualised, money-weighted since inception), the values table and the chart for
all accounts and for one account, the time-weighted and money-weighted tables (YTD, 2024, since inception) cell by
cell, no data-quality tag, and another user seeing none of it (404 for F's account scopes); AC-9
(`ac9-income.spec.ts`) with `questrade/synthetic_income` for user G (a CAD and a USD payer with dividends in
`market/e2e`): the paid-income summary (trailing gross, withholding and net, one payment without an FX rate counted),
the forward-income summary labelled as an estimate (forward income and yield, yield on cost as a historical personal
metric), income by year and quarter, top income holdings with their share, forward income by position, upcoming
payments with estimated pay dates, the payments table, and another user seeing none of it; AC-10, AC-11 and AC-13
(classification) (`ac10-diversification.spec.ts`) with `questrade/synthetic_diversification` for user H: security
types from the recorded `instrumentType`, the market-value summary and concentration, sector allocation with the
unclassified bucket flagged, region, currency and account type, the position left out without a price, a sector
override and an exposure-region override on the security page (original kept, the region override removed again)
moving the allocation, sector targets adding up to 90% (flagged) with variances in pp and CAD, the bulk editor and a
CSV file (D-43: two cells saved under one reason, the export, a file that removes an override with an unknown symbol
and an extra column reported), and another user
seeing none of it; AC-5 (`ac5-reconciliation.spec.ts`) with `questrade/synthetic_reconciliation` for user I: a
holdings file previewed as a snapshot (lines, "nothing is written to the ledger") and committed, the snapshot listed
with its unresolved difference, the line-by-line comparison with the planted difference, accepting it with a note
("Reconciled (1 accepted)"), removing the acceptance (the difference returns, the history keeps it), the history
gap on the Accounts page closed by an opening-positions CSV, a snapshot typed in from a statement that reconciles and
replaces the file's, and another user seeing none of it. The stack's
portfolio-api runs on the same fixed clock (`API_NOW`). After Playwright, `scripts/e2e.sh` checks that every stored original is
byte-identical to one of the fixture files and read-only (AC-2, D-12).

## Private smoke test
`make smoke-private` (`scripts/smoke-private.sh`, `importer/smoke.py`) runs the importer's parsers on everything in
`data/`, on Oliver's machine only:
1. accounts come from `data/accounts.md` (columns `Account Number`, `Type`, `Broker`); every `.csv`/`.xlsx` in
   `data/questrade/` and `data/wealthsimple/` goes to that broker's snapshot parser when it is a holdings file
   (recognised by shape, D-44: lines by status), else to its activities parser, and files that refuses are counted
   as "not an activities export"; `data/opening-positions.csv`, when present, goes to the opening parser (D-24);
2. per file: rows that would be added and rows the duplicate rule (D-8) would drop as already stored by an earlier
   file; per account: rows by status (ok / warning / error), plus unmapped rows and rows of untracked accounts; the
   importer's warning and error codes with counts; per broker: the ledger rows a commit of every file would hold;
3. files and accounts are numbered ("file 2 of 3", "account 1 (RRSP)", the position in `accounts.md` and its type),
   never named: no account numbers, names, file names, dates, symbols or amounts, so the output is safe to paste
   into a chat. A crashing parser is reported by exception type and source line only, and fails the run;
4. reconciliation (#46): the ok and warning rows of every activity file (duplicates across files dropped, D-8) and
   the opening positions are replayed per account up to its newest holdings file: quantity per symbol (buys,
   transfers in and DRIP add; sales and transfers out take away; splits, symbol changes and journals as signed) and
   cash per currency as the sum of net amounts. Per account: "positions m of n match, cash m of n match", PASS or
   FAIL with the count per kind of difference (quantity differs, missing in the ledger, missing in the holdings
   file, cash differs) and the error rows left out (a commit needs them fixed, so a difference next to them may only
   mean "fix the preview"); per broker: accounts that match, and unmapped rows left out. Differences are reported,
   not a failure of the run. Tolerances as D-11. This is a simplified replay (no transfer pools, a security is its
   symbol): the app's reconciliation (`internal/reconcile`) is the reference.
It runs in a throwaway importer container with `data/` mounted read-only, no network, a read-only file system and no
database, so nothing from `data/` is written anywhere. `tests/test_smoke.py` runs it on the synthetic fixtures
(including `questrade/synthetic_reconciliation` with and without its opening positions) and checks that no value from
them reaches the output. Excluded from CI.

## Continuous integration
When a remote repo exists: GitHub Actions (or similar) runs `make test` on every push and `make e2e` on the main
branch. Until then, run them locally before each commit.
