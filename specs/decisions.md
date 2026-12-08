# Decisions and PRD review

Status: proposed 2026-11-19; Oliver's answers folded in on 2026-11-20, 2026-11-21, 2026-11-23, 2026-11-24 and 2026-11-25; D-35 confirmed 2026-11-26; D-36 and D-37 confirmed 2026-11-27. D-38 confirmed 2026-11-27 (Q-21). D-39 confirmed 2026-11-27 (Q-22). D-40 confirmed 2026-11-30 (Q-23). D-41 confirmed 2026-12-01 (Q-24). D-42 and D-43 confirmed 2026-12-01 (Q-25). D-44 confirmed 2026-12-03 (Q-26). D-45 approved 2026-12-08.
Source of requirements: `chatgpt/docs/portfolio-tracker-requirements.md` (the PRD).
This file records (a) where the PRD needs clarification or a change and (b) every design decision taken to satisfy it.
Each decision has an ID; specs reference them as `D-n`. Superseded decisions stay here, marked as such.

## Verdict on the PRD

The PRD is sound and implementable. It fixes the right priorities: ledger as system of record, auditability,
"never show a fake zero", and imports without broker credentials. It changes the earlier design in five big ways:

| Change vs. first design | Impact |
| --- | --- |
| Multi-user with authentication and isolation | `user_id` on every owned row, login, sessions |
| Time-weighted return is the primary metric | Needs a daily valuation series back to the first transaction |
| 30-minute price/FX refresh with visible status | Scheduler, refresh-run log, staleness rules |
| Import preview, correction, reconciliation | Staging tables, overlay corrections, broker snapshots |
| ETF look-through, ACB tax and benchmarks deferred | Smaller v1; resolves the all-in-one ETF question for now |

## Recommended PRD amendments

These are gaps or ambiguities. Each is resolved by a decision below; Oliver should confirm or override.

1. **Transfers across the registered / non-registered boundary.** PRD 4.3 only defines internal transfers for the
   all-portfolio scope. A TFSA -> non-registered transfer is internal to "all accounts" but external to both
   subtotals and to each account. -> D-4.
2. **Reconciliation needs a broker snapshot.** FR-4 compares against "broker-reported holdings/cash snapshots" but
   no snapshot input is in scope. Add snapshot import (positions CSV) and manual snapshot entry. -> D-11.
3. **30-minute refresh vs. data reality.** Official FX (Bank of Canada) is daily. Refresh should run during market
   hours only; outside hours the status is "Market closed", not "Stale". -> D-3.
4. **Sector view and funds.** An eleven-sector GICS view cannot place QZGR, XEF or KILO. Add non-GICS buckets for
   funds and allow a manual single-sector assignment for sector ETFs (XIT, FIE). -> D-9.
5. **Region by fund domicile is misleading.** XEF (EAFE equities) is Canadian-domiciled and would show as Canada.
   Keep domicile as the PRD default but allow a manual "exposure region" override per fund. -> D-10.
6. **Duplicate rows that are legitimate.** Two identical buys on the same day are real trades, not duplicates.
   Define the duplicate rule precisely. -> D-8.
7. **"Valuations in CAD, USD and EUR".** Read as a reporting-currency switch (default CAD), not three columns
   everywhere. -> D-6.
8. **Per-security TWR "where meaningful".** Define it: only over periods with a non-zero position. -> D-4.
9. **Spreadsheet features missing from the PRD.** Beta, market-cap group, dividend-growth rating, the
   yield x growth matrix, "next payment" and the index benchmark are absent. Benchmark is a phase-2 item.
   Resolved: keep market-cap group, drop the rest. -> D-19.
10. **Correctness acceptance.** Acceptance criteria say "view X" but never "X is correct". Add golden-file
    fixtures with hand-computed results (see `specs/testing.md`).
11. **Security identity over time.** Ticker changes, mergers and spin-offs need a stable internal security id
    with symbol history. -> D-15.
12. **Samples.** Resolved: Wealthsimple activities and holdings, Questrade full-history activities and investment
    summary are in `data/` (private).
13. **Robo accounts at any broker.** FR-12 only names Questwealth, but robo accounts exist at Wealthsimple too, and a
    robo account is also a TFSA/RRSP/etc. Model "managed" as a flag next to the tax type, not as an account type.
    -> D-14.
14. **GICs in history.** GICs are out of scope in PRD 3.2, but short GICs appear in tracked accounts' history; without
    minimal support cash cannot reconcile. -> D-26.

## Decisions

### D-1 Users and authentication
- Local accounts stored in Postgres; passwords hashed with argon2id; HTTP-only, SameSite=Lax session cookie.
- No self-signup in v1. Users are created with an admin CLI (`ptctl user create`); password reset via the same CLI.
  This answers the PRD's account-recovery open item for v1.
- Every user-owned table has `user_id NOT NULL`. The API sets `app.user_id` per transaction and Postgres
  row-level security policies enforce isolation as a second line of defence.
- Only `portfolio-api` talks to the browser for authenticated data; other services are internal (D-16).

### D-2 Portfolios
One portfolio per user in the v1 UI. The `portfolios` table exists so more can be added without migration.

### D-3 Market data and refresh
- Provider interface with two implementations at start: Yahoo Finance via `yfinance` (quotes, daily history,
  metadata, dividends) and Bank of Canada Valet API (official daily USD/CAD, EUR/CAD).
- Intraday FX for the current valuation comes from Yahoo (`USDCAD=X`, `EURCAD=X`); historical and transaction-date
  FX use Bank of Canada. Every observation stores its source and timestamp.
- Schedule: every 30 minutes 09:30-16:30 America/Toronto on exchange trading days, plus a close snapshot at 17:15.
  Outside that window no refresh runs and status shows "Market closed - last close <date>".
- Status per run: Success (all symbols), Partial (some failed), Failed (none). A valuation is Stale when its price
  is older than 2 refresh intervals during market hours, or older than the previous trading day's close otherwise.
- Missing price: last known price is carried forward and flagged; never zero (NFR-4).
- Implementation (#26, 2026-11-28, for Oliver's review): Yahoo's chart API is called directly with `httpx` instead
  of through `yfinance`, so tests replay recorded responses exactly and prices stay decimals from the JSON text
  (`market-data.md`, implementation notes). The provider interface and the rules above are unchanged.

### D-4 Time-weighted return
- Daily chain-linked TWR in the reporting currency. External flows are assumed at the start of the day:
  `r_d = V_d / (V_{d-1} + F_d) - 1`, `TWR = prod(1 + r_d) - 1`.
- A flow is external relative to the scope being measured. Transfers between two accounts inside the scope net
  to zero; transfers that cross the scope boundary are external flows of that scope. This applies to all-accounts,
  registered, non-registered, broker and account scopes alike.
- In-kind transfers are flows at market value on the transfer date.
- Commissions, account fees and withholding tax are not flows; they reduce return.
- Periods: YTD, each completed calendar year, since inception (annualised when longer than one year, and labelled).
- Per-security TWR: same formula on the position, with buys/sells as flows and income as return, computed only over
  days with a non-zero position.
- Days without a valid price or FX rate are flagged; a period containing a flagged day shows a data-quality badge.

### D-5 Money-weighted return (XIRR)
External flows of the scope plus terminal value; Newton-Raphson with bisection fallback. If fewer than two flows or
no convergence, show "Not available" with the reason, never 0%.

### D-6 Currencies
- Currencies are rows (CAD, USD, EUR seeded). Every money value is stored in its native currency with ISO code.
- Reporting currency is a per-user setting (default CAD), switchable to USD or EUR in the UI.
- Transaction-date FX: the broker's implied rate when the export provides both legs, else Bank of Canada for that
  date (previous business day if missing), else flagged.

### D-7 Corrections and immutability
Imported ledger rows are immutable. User corrections are stored in `transaction_corrections` (field, old value,
new value, user, time, reason). The effective ledger is the view `v_ledger`. Voiding a row is a correction.

### D-8 Duplicate detection
- File level: SHA-256 of the uploaded bytes; an identical file is rejected with a link to its earlier import.
- Row level: natural key = hash(broker, account, trade date, action, symbol, quantity, price, net amount, currency).
  If the incoming file has k rows with the same natural key and the ledger already has m, insert max(0, k - m)
  and report the rest as duplicates. This keeps legitimate identical trades and makes overlapping re-imports safe.

### D-9 Sector taxonomy
- Canonical: the 11 GICS sectors. A mapping table translates provider names
  (Yahoo "Technology" -> Information Technology, "Financial Services" -> Financials, "Consumer Cyclical" ->
  Consumer Discretionary, "Consumer Defensive" -> Consumer Staples, "Healthcare" -> Health Care,
  "Basic Materials" -> Materials).
- Extra buckets outside GICS for funds and cash: Multi-sector fund, Fixed income, Commodity, Cash.
- Default for a broad ETF (QZGR, XEF) is Multi-sector fund. A user override can assign one sector to a sector
  ETF (XIT -> Information Technology, FIE -> Financials). Look-through stays deferred (PRD 3.2).

### D-10 Region
Default region = issuer domicile (stocks) or fund domicile (funds), per FR-11. Optional manual `exposure_region`
override per security (e.g. XEF -> International Developed). Reports show which basis each row uses.

### D-11 Reconciliation input
Reconciliation answers: "does what the app computed from my transaction history match what the broker says I
hold?" The broker side is a snapshot per account and as-of date (quantity per security, cash per currency).
It comes from a holdings file downloaded from the broker (D-22) or is typed in from a statement.
Default tolerances: quantity within 0.0001 units, cash within 0.01 of the currency. Configurable per account.

### D-12 File storage
Original uploads are stored unchanged on a Docker volume, content-addressed (`files/ab/abcdef....xlsx`), with
metadata in `source_files`. Deletion only through an explicit retention action (NFR-3).

### D-13 Valuation cache
`daily_positions` and `daily_values` (per account, per security, per day) are materialised. Any import, correction,
override or price backfill marks the account dirty from the earliest affected date; a background job in
`portfolio-api` recomputes forward. Reports read only from these tables plus live quotes for today.

### D-14 Robo (managed) accounts
Applies to any broker's robo account (Questwealth, Wealthsimple managed portfolios). The account keeps its tax
type (TFSA, RRSP, ...) and has `management = 'robo'`, which implies `analysis_level = 'account'`. Its trades are
imported normally so value, cash, fees and performance are correct, but holdings, income and diversification
reports show it as one line ("<account name> portfolio", asset class Managed portfolio, sector Multi-sector fund)
with a visible "account-level only" label (FR-12). Registered/non-registered subtotals use its tax type.

### D-15 Security identity
Securities have an internal id. `security_symbols` keeps (symbol, exchange, valid_from, valid_to);
`security_aliases` maps broker codes (Questrade `H007816` -> IYW). Mergers and spin-offs are ledger events linking
old and new security ids.

### D-16 Architecture
Four application services plus Postgres, Docker Compose, unchanged in spirit from the first design but with
auth centralised: the browser talks only to `portfolio-api` (through Caddy); the API proxies uploads to the
`importer` on the internal network. See `specs/architecture.md`.

### D-17 Cost basis
Average cost per account (FR-8), tracked in native currency and in reporting currency at transaction-date FX.
The aggregate view shows a weighted informational average. No tax ACB pool in v1; schema keeps full history.

### D-18 Backups
Nightly `pg_dump` of the database plus a copy of the `files` volume into `./backups/` on the host (git-ignored),
30 days retained. Restore procedure documented in `specs/architecture.md`.

### D-19 Spreadsheet features
From the old spreadsheet, keep **market-cap group** (Mega > $200B, Large > $10B, Mid > $2B, Small > $0.3B, else
Micro; funds get "Fund") as a diversification dimension. Drop beta, dividend-growth rating, the yield x growth matrix
and "next payment". The spreadsheet's holdings are dummy data: use it only as a feature reference, never import it.
No RBC broker support in v1.

### D-20 Private account data
The real account inventory lives in `data/accounts.md`, and real exports in `data/`; the folder is git-ignored.
Nothing derived from them (account numbers, names, opening dates, balances, holdings) may appear in specs, code,
tests, fixtures or commit messages. Accounts are created in the app through the UI or `ptctl`, and test fixtures are
synthetic files that mimic each broker's format.

### D-21 Fees paid from an account
Every FEE row reduces return, including subscription fees paid from an investment account; refunds of fees
(e.g. management-fee refunds) are negative fees. Not external cash flows. Confirmed by Oliver.

### D-22 Snapshot sources (and untracked accounts in any file)
Broker snapshots for reconciliation come from the brokers' holdings files, specified in `specs/import-snapshots.md`:
Questrade "Investment Summary" XLSX (sheets Balances and Positions) and the Wealthsimple holdings report CSV.
These files, and activity exports too, can contain accounts the tracker does not know. Rows for unknown account
numbers are skipped and listed as "not tracked"; every total is computed from tracked accounts only. The preview
offers to create the account if the user wants to track it after all.

### D-23 Transfers to or from untracked accounts
A transfer whose other side is not a tracked account behaves exactly like a withdrawal (out) or a contribution (in):
an external flow for every scope. Cash transfers use the cash amount; in-kind transfers use the broker-reported
market value, else the market value on the transfer date. Shares that come back in start a new average cost at that
value, so book value can differ from the broker's (the broker may keep the original cost); reconciliation compares
quantities and cash, not book value. If the other side later becomes a tracked account, the user links the two legs
and they turn into an internal transfer.

### D-24 History start vs. account opening date
Each account has `opened_on`. After every import, a data-quality check compares it with the earliest transaction of
the account: a gap of more than 31 days raises `history_gap_start`, and any position or cash that cannot be
explained (e.g. a sale without a prior buy) raises `negative_holding`. The fix is a fuller export or **opening
positions**: security, quantity, cost and date (cash too), entered in the UI or imported from a CSV (format in
`specs/data-quality.md`), stored as TRANSFER_IN rows with `origin = 'opening_balance'`, external flows on that
date (FR-2 migration metadata). Oliver's opening positions are in `data/opening-positions.csv` (private).

### D-25 Questrade format stability
Questrade's activity export keeps one column layout across date ranges and accounts (confirmed with the
full-history export). New action codes may appear; unknown codes become error rows that the user maps once.

### D-26 Minimal GIC support
GICs found in history are imported so cash and value reconcile: one security per GIC (`security_type = 'gic'`,
issuer, rate, maturity from the description), bought and redeemed at 1.00 per unit, valued at principal (no accrued
interest), interest as INTEREST income, asset class Fixed income, sector bucket Cash. No GIC analytics beyond that;
full GIC support stays phase 2 (PRD 3.2).

### D-27 Detecting internal transfers
A deposit, withdrawal or transfer row whose description contains another tracked account's number (digits only,
broker suffixes and dashes ignored) is an internal transfer. The importer pairs it with the opposite row in the other
account (same date +/- 3 days, same amount and currency) under one `group_id`; if the other side is not imported
yet, the row stays "awaiting counterpart" and is linked automatically when it arrives. Internal transfers are not
external flows for scopes containing both accounts (D-4), even when the tax wrapper treats them as a withdrawal and
a contribution (e.g. TFSA to FHSA).

### D-28 Overlapping exports
Several activity files per broker may overlap in time and accounts. They are imported one by one; the duplicate
rule (D-8) drops rows already in the ledger and keeps the rest, so older and newer exports can be combined.

### D-29 Dividend share-count check
Where the broker states the shares a dividend was paid on (Questrade: "ON n SHS"), the importer compares it with the
ledger's quantity on the record date. A mismatch raises `dividend_share_mismatch`, which usually points to missing
history or a missing opening position.

### D-30 Repository and branching
One GitHub repository (monorepo) with one folder per service; branching, versioning and pull-request rules are in
`CONTRIBUTING.md`. `main` holds only tagged releases (`ver-x.y.z`), `dev` is the integration branch, every change
lands on `dev` through a reviewed pull request from a feature branch.

### D-31 Opening positions without a known cost
When the real purchase cost of an opening position is unknown, the user may enter it without cost: the app uses the
market value on the opening date as cost, labels it "estimated cost" everywhere it appears, and the user can replace
it later (a correction, D-7).

### D-32 Access to users and sessions
`core.users` and `core.sessions` hold no portfolio data and are needed before a user id is known (login, session
lookup), so they have no RLS policy. Instead the request role `pt_app` has no privileges on them at all; the API
reaches them only through a few `SECURITY DEFINER` functions with a fixed purpose (verify login, create, touch and
revoke a session, read the signed-in user's profile). User creation and password reset stay in `ptctl`, which
connects as the database owner (D-1). Confirmed by Oliver 2026-11-24.

### D-33 Sessions, passwords and CSRF
Answers the PRD's open "password policy" item for v1. Confirmed by Oliver 2026-11-24.
- Passwords: at least 12 characters (no composition rules), at most 1024 bytes; argon2id, 64 MiB, 1 pass, 4 lanes
  (RFC 9106), stored in PHC format so parameters can be raised later. At most 4 hashes run at once.
- Sessions: absolute lifetime 30 days, ended after 7 days without a request; a password reset (`ptctl user
  set-password`) ends all sessions of that user; disabling a user ends them too. Expired rows are removed when the
  same user logs in again.
- Cookie `pt_session` = session id + HMAC-SHA256 with `SESSION_SECRET` (at least 32 bytes); HttpOnly, Secure (unless
  the transport is plain HTTP on loopback, D-34), SameSite=Lax, Path=/.
- Login failures for an unknown email, a disabled user and a wrong password give the same 401 after the same
  hashing work. Emails and passwords are never logged.
- CSRF: every POST/PUT/PATCH/DELETE must be `application/json` (415 otherwise); browsers cannot send that cross-site
  without a CORS preflight, which the API never grants. Together with SameSite=Lax this replaces CSRF tokens.
- Not in v1: login rate limiting and lockout (the app runs on a private network; revisit before exposing it).

### D-34 Secure cookie flag follows the transport
Amends D-33's cookie flags. Fix approved by Oliver 2026-11-25. Found while testing M1: Safari drops `Secure` cookies on
`http://localhost` and `http://127.0.0.1`, so sign-in silently failed there; Chromium and Firefox keep them.
- Compose serves the app over plain HTTP on 127.0.0.1 and sets `COOKIE_SECURE=false` by default. On loopback the flag
  protects nothing: the cookie never leaves the machine. HttpOnly, SameSite=Lax and the HMAC signature are unchanged.
- `COOKIE_SECURE=true` is required once the app is served over HTTPS, which in turn is required before it is
  reachable from another machine. The API binary on its own still defaults to `true`. The LAN setup (D-45) sets
  it to `true`.
- The sign-in page checks that the session works right after login and says so when the browser did not keep the
  cookie, instead of showing the sign-in page again without a message (NFR-4).
- `make e2e` runs in Chromium, Firefox and WebKit (Safari's engine).

### D-35 Database roles and write paths for the ledger and imports
Confirmed by Oliver 2026-11-26 (M2, issue #13).
- **Importer role.** The importer parses untrusted files, so it never gets the owner's credentials. It connects as
  its own login role `pt_importer` (no BYPASSRLS) and sets `app.user_id` per transaction from the user id that
  portfolio-api passes with each internal call, so the same RLS policies apply. The migration creates the role
  without login; portfolio-api enables login with `IMPORTER_DB_PASSWORD` when the importer service is added (#14).
- **Who writes what.** pt_importer: SELECT on the reference tables, accounts, securities, symbols, aliases and
  transactions (to resolve rows and pre-check duplicates); SELECT, INSERT, UPDATE on `imports.*`. pt_app: inserts
  transactions, corrections, securities, symbols and its own aliases; reads `imports.*`; updates only a batch's
  status, committed_at and counts (commit, discard). Row corrections in the preview go through the importer, which
  re-validates the row. Neither role may DELETE anything or UPDATE the ledger.
- **Security master is shared.** Securities and symbols are global facts, so any user's import may add them, and a
  SYMBOL_CHANGE may close a symbol period (`valid_to`), visible to every user. Accepted for a private, invited-users
  install; per-user aliases cover broker codes. Global aliases are maintained by the owner only.
- **Late transfer legs.** When the other leg of an internal transfer arrives (D-27), the link (`group_id`,
  `counterparty_account_id`, `transfer_status`) is written as corrections with reason "linked automatically
  (D-27)", never as an UPDATE of the stored row (D-7).
- **Duplicates count stored rows.** The row duplicate rule (D-8) counts `core.transactions`, not `v_ledger`, so
  re-importing a file does not bring back rows the user voided.

### D-36 Preview corrections: rules, exclusions and account links
Proposed 2026-11-26 (M2, issue #17); confirmed by Oliver 2026-11-27 (Q-19).
- **Fixes are rules, not row patches.** What a user fixes in the preview is almost always a fact about the broker's
  file that recurs: an action the parser has no mapping for, or a symbol or broker code it cannot place. Both are
  saved per user and broker in `imports.import_rules` and the batch is parsed again from the stored original, so
  every row with the same action or code changes at once, and later files need no fix. An action rule
  (`"Activity Type|Action"` for Questrade, `"activity_type|activity_sub_type"` for Wealthsimple -> ledger type) is
  used only where the parser has no mapping of its own; a symbol rule (file symbol or code -> symbol + exchange)
  wins over an alias, never applies to GIC codes (D-26), and is shown on the row (`action_rule`, `symbol_rule`).
  Rules can be changed, not deleted (D-35: nobody deletes); they never change committed rows (FR-3 item 8).
- **Aliases follow at commit.** A broker code's rule names a listing, not a security id; the security may not exist
  before the first commit. Commit (#18) resolves the listing against the security master and then writes the
  user's `security_aliases` row, so `security_aliases` stays the commit-time source of truth.
- **Exclusion** is the only per-row edit (`import_rows.user_edits = {"excluded": true}`); an excluded row keeps its
  messages, does not block commit and can be taken back in. Skipped rows (untracked or other accounts) cannot be
  excluded.
- **Untracked accounts.** The preview lists each untracked account number with the importer's proposal. The user
  either creates the account (accounts API, number filled in) and asks for a re-parse, or links the number to an
  existing account that has none (`PATCH` with `account_id`; an account with another number is refused, not
  overwritten). The number is stored on the account, so every later file finds it.
- **Write paths (D-35).** Rules and row edits are written by the importer, which re-validates; portfolio-api only
  checks the session and the batch, sets the account number and discards batches.
- **Upload CSRF.** Uploads are `multipart/form-data`, which a cross-site form can send. `POST /api/imports` must
  carry `X-Requested-With: portfolio-tracker`: forms cannot set headers and a cross-site fetch with one needs a CORS
  preflight the API never grants. Every other write still has to be `application/json` (D-33).

### D-37 Commit: duplicates, securities and links
Proposed 2026-11-26 (M2, issue #18); confirmed by Oliver 2026-11-27 (Q-20).
- **One transaction, all or nothing, one at a time.** `POST /api/imports/{id}/commit` inserts the batch's `ok` and
  `warning` rows under a database-wide advisory lock (duplicate counts and the shared security master must not move
  underneath it). Rows with errors block it (fix or exclude, D-36); so does a security it cannot place, and then
  nothing is written.
- **Duplicates (D-8, D-35).** Per natural key, the first m of the batch's k rows are the m rows the ledger already
  stores (voided ones included); the remaining max(0, k - m) are inserted. A duplicate row still links: it stands for
  the ledger row it matched. The batch's counts gain `inserted` and `duplicate`, and each committed row shows its
  outcome and ledger id; the importer's staged rows stay untouched (D-35).
- **Securities.** A row's security is, in order: the alias's security id; for a GIC, the security behind the user's
  alias for its code, else a new `gic` security with the terms from the description plus that alias (D-26); else the
  listing (symbol and exchange, from the file, a symbol rule or the importer's proposal: committing a warning row
  accepts its proposal) looked up in `security_symbols` on the trade date. An unknown listing becomes a new security
  whose type stays NULL ("not classified yet", NFR-4) until market data classifies it (M4). An open exchange
  (Wealthsimple, `import-wealthsimple.md` rule 2) needs exactly one listing of that symbol in the master. A
  Questrade dividend symbol without `.TO` that the file does not explain is not left open: a CAD row gets a TSX
  proposal instead, since the master may know only a US listing of the same ticker (`import-questrade.md`, Symbol
  resolution step 1; Oliver, 2026-11-27, #58). A symbol
  with periods none of which covers the date, an ambiguous or unknown open listing, or a code without alias, rule or
  proposal refuses the commit with the rows (`unresolved_securities`); the user fixes them with symbol rules. Broker
  codes resolved this way are saved as the user's aliases.
- **Symbol changes (D-15).** The new ticker of a SYMBOL_CHANGE pair that the master does not know yet becomes the old
  security's symbol from the change date; the old symbol's open period ends that day. A ticker the master already
  knows keeps its own security, and the pair's shared group carries the change. The old leg (shares out) names the
  ticker as it was until the change, so its listing is looked up on the day before the change date; a change the
  master already knows (from another file or user) then resolves both legs to the same security.
- **Groups.** All legs of an in-file group (FX, symbol change, journal, split) get one `group_id`; a leg already in
  the ledger lends its group, or receives the new one as a correction.
- **Withholding tax.** A tax row's `related_id` is its dividend (a new row or the ledger row a duplicate stands for);
  an allocated tax row points at the dividend with the largest share. Every dividend records the tax attributed to it
  in `withholding_tax` (a correction for one already in the ledger, added to what it had), so income reports can show
  per-dividend withholding while cash comes from the WITHHOLDING_TAX rows.
- **Internal transfers (D-27).** A leg awaiting its counterpart pairs with a leg in the other account (new or in the
  ledger) that names this account, goes the opposite way, has the same currency and the opposite amount (in kind: the
  same security and quantity), at most three days apart; the nearest wins. Both get one `group_id` and `linked`; a
  ledger leg gets them as corrections. Unpaired legs stay `awaiting_counterpart`.
- **FX rate.** A broker-stated rate is stored as `fx_rate_to_cad` only on USD rows; on a CAD row it described a US
  listing's price and stays in `raw`.
- **Not stored yet.** `pay_date` and `shares_on` stay in `raw`; the share-count check (D-29) and marking accounts
  dirty for the valuation cache (D-13) arrive with M6 and M5.
- Every corrective link uses the reason "linked automatically at import commit (D-37)".

### D-38 Holdings before market data
Proposed 2026-11-27 for M3 (issues #22-#25); confirmed by Oliver 2026-11-27 (Q-21).
- **Book currency.** Average cost and book value are kept per account and security in the currency the position was
  paid in, and in CAD at the transaction's rate (D-17). A US security bought in CAD keeps a CAD book; a missing rate
  leaves the value unknown and flagged (`fx_missing`) until M4 brings Bank of Canada rates (`calculations.md`).
- **No prices yet.** M3 ships without market data: market value, unrealized gain, total return and weight read "No
  price" and totals say what they exclude, never 0 (NFR-4). M4 fills them in.
- **Cost unknown.** An in-kind transfer in from outside without a broker value has unknown cost until M4 can value
  it on its date (D-23, D-31).
- **Managed accounts.** Robo accounts (D-14) show their positions in "By account" with the label "Managed,
  account-level only", and are left out of "By security" with a note (FR-12).
- **Closed positions.** Positions sold to zero stay listed behind "Show closed positions", for their realized gain and
  income.

### D-39 Market data in M4
Proposed 2026-11-27 for M4 (issues #26-#30); confirmed by Oliver 2026-11-27 (Q-22).
- **Privacy of provider requests.** market-data is the only service with internet access and sends only ticker
  symbols (and currency pairs) to Yahoo and the Bank of Canada; never accounts, quantities, amounts or names. Yahoo
  still learns which tickers this instance follows. `MARKET_DATA_PROVIDER=off` turns all requests off (no prices).
- **Universe without crossing RLS.** market-data's own role `pt_market` reads the universe through a
  `SECURITY DEFINER` function that returns securities and their first trade date only, not who holds them.
- **Computed on read until M5.** Market value, unrealized gain and weight are computed when holdings are read; the
  daily valuation cache (D-13) arrives with performance (M5). CAD is the only reporting currency until then (D-6).
- **Filling M3's gaps.** USD rows without a broker rate take the Bank of Canada rate of the trade date (D-6); in-kind
  transfers without a value take that day's close, labelled estimated (D-23, D-31).
- **Overrides.** Per user, per security and date (prices) or pair and date (FX), with a reason; current valuations
  use an override while it is at least as recent as the newest provider value; removing one supersedes it and the
  provider value returns (FR-5, NFR-3).
- **Unpriceable securities.** GICs at 1.00 (D-26). A security Yahoo does not know shows "No price" (excluded from
  totals, flagged) until the user enters a price override.
- **Deterministic tests.** Providers are tested with recorded HTTP; the e2e stack runs market-data with
  `MARKET_DATA_PROVIDER=fixture` and a fixed clock, so `make e2e` needs no network.

### D-40 Performance in M5
Proposed 2026-11-30 for M5 (issues #31-#34); confirmed by Oliver 2026-11-30 (Q-23).
- **Daily cache.** `daily_positions` and `daily_values` hold one row per account and day (positions: per open
  security) from the account's first ledger row to yesterday in America/Toronto. Today is computed on read from the
  current prices and rates, as Holdings does. A recompute replays the whole ledger and rewrites the account's rows
  from the dirty date, so the result does not depend on where it starts (D-13). Commits, corrections, overrides and
  new provider closes or rates mark accounts dirty; a performance request first brings the caller's own dirty
  accounts up to date (it never reads an outdated cache), and a background worker does the rest. The cache is
  derived, so portfolio-api may delete and rewrite it; the no-delete rule of D-35 stays for the ledger and imports.
- **A day's price and rate.** The day's close, else the last close before it (weekends, holidays); the user's
  override of that day, or of a later day than the close, wins (D-39). A close more than 5 days older than the day
  flags the day `stale_price`. Rates the same with Bank of Canada daily rates and FX overrides (`stale_fx` when more
  than 7 days old); a row's own broker rate still converts the row (D-6).
- **No market price at all.** A position whose security has no close or override on or before the day is valued at
  its last trade price in the ledger (buy, sell or DRIP price, or a transfer's value per share), flagged
  `trade_price`, so buying a security Yahoo does not know is not a 100% loss. Without a trade price either, the
  position is left out of the day's value and the day is flagged `no_value`. Holdings keeps "No price" (D-39).
- **Flows.** Deposits, withdrawals, grants and every transfer leg are flows of their account: cash at its amount,
  in kind at the broker's value, else at the day's value of the shares (D-23, D-24). Both legs of an internal
  transfer are valued at the day's value of the shares, so in a scope with both accounts they cancel on the same
  day (D-4, D-27); legs dated on different days count on their own days, except that a receiving leg dated
  before its giving leg counts when its shares arrive (the giving leg's day). Fees, commissions and withholding tax are
  not flows (D-21).
- **What is reported.** For all accounts, registered, non-registered and each account (managed ones included,
  D-14): value now, net contributions, gain, TWR and money-weighted return for YTD, each completed calendar year
  and since inception. Since inception, both returns are annualised when the history is longer than a year, and
  labelled; every other period shows its own return (not annualised), so a short period never shows an extreme
  annual rate. Per-security returns are on the security page (#88).
- **Data quality.** Every value and return carries `data_quality` (`ok` or `degraded`) and its flags with the
  number of days affected (NFR-4); a return that cannot be computed is "Not available" with the reason, never 0%
  (D-5).
- **CAD only.** The reporting currency stays CAD in M5; USD and EUR reporting (D-6) comes later.

### D-41 Income in M6
Proposed 2026-12-01 for M6 (issues #35-#37); confirmed by Oliver 2026-12-01 (Q-24).
- **A payment.** Each DIVIDEND, DISTRIBUTION and INTEREST row is one payment on its trade date (the pay date). Kind:
  interest; distribution (a DISTRIBUTION row, or a DIVIDEND of an ETF, fund or REIT, since Wealthsimple calls every
  payment a dividend); else dividend. Gross = `gross_amount`, else `net_amount`; withholding = the tax attributed to
  it (`withholding_tax`, D-37) plus any difference between gross and `net_amount`; net = gross - withholding. A tax
  row linked to no dividend (unlinked tax, a non-resident tax rebate) is its own line, "withholding adjustment"
  (gross 0), so gross - withholding always equals the cash received. A DIVIDEND that shares its group with a DRIP
  row shows the DRIP's shares and amount; it stays income (neither broker's export has DRIP rows so far, so this
  shows once a DRIP row is in the ledger). Return of capital is listed separately and is not income (it lowers book
  value, D-38). Special distributions cannot be identified in either broker's export yet and are not reported
  separately.
- **CAD.** A payment converts at its broker rate, else the Bank of Canada rate of its pay date (D-6), as Holdings
  does. Without a rate its CAD amounts are unknown, flagged `fx_missing`, and totals say how many payments they
  leave out (NFR-4).
- **Groupings.** Month, quarter, year, account, security and payment currency, gross, withholding and net; trailing
  12 months (pay dates after the same day a year ago, up to today); top 10 securities and each security's share of
  trailing income (concentration by issuer: a security is its own issuer, a GIC its issuing bank). Sector and region
  need the classification of M7 and are added there. A managed account's payments show as one line, "<account>
  portfolio" (D-14).
- **Estimates** (labelled "estimate" everywhere), from the provider's per-share dividends by ex-date
  (`market.dividend_events`) for open positions in self-directed accounts:
  - payments per year: the number of ex-dates in the year up to the latest, rounded to 1, 2, 4 or 12; a security
    whose latest ex-date is more than 1.5 payment intervals ago has no estimate ("no recent dividends");
  - forward income = quantity x latest amount x payments per year, in CAD at the current rate; forward yield =
    forward income / market value; trailing yield = per-share amounts with an ex-date in the last 12 months /
    current price;
  - yield on cost = forward income / book value in CAD, labelled "historical personal metric";
  - a GIC: forward income = principal x rate until its maturity; no schedule;
  - upcoming schedule for the next 12 months: ex-dates stepped from the latest by 12 / payments-per-year months,
    amount = quantity now x latest amount; pay date = ex-date + the median days from ex-date to the user's own past
    payments of that security (0-45 days), else unknown (listed by ex-date).
- **Scopes.** All accounts, registered, non-registered and each account, as Holdings (calculations.md).

### D-42 Diversification in M7
Proposed 2026-12-01 for M7 (issues #38-#41); confirmed by Oliver 2026-12-01 (Q-25).
- **No metadata provider.** Yahoo's quoteSummary (sector, industry, country, market cap) needs a browser session
  token, and it refused the generic client (D-39: the client stays generic, never a browser). M7 therefore classifies
  from what is known without it, and from the user's overrides; a provider can fill the same fields later (Q-25).
  Q-25 (1) answered: the user enters them, many at once in the bulk editor or a CSV file (D-43).
- **Security type.** The chart API already sends `instrumentType` with every history request: EQUITY -> `stock`,
  ETF -> `etf`, MUTUALFUND -> `fund`. market-data sets it on a security whose type is still NULL (D-37) through
  `market.classify_security(id, type)`, which changes nothing else; a REIT stays `stock` until the user says so.
- **Fields, per user and security** (`v_security_effective`'s role is taken by `internal/classify`): `type`,
  `sector` (the 11 GICS sectors plus Multi-sector fund, Fixed income, Commodity, Cash; D-9), `industry` (text),
  `asset_class` (Equity, Fixed income, Cash, Commodity, Real estate, Multi-asset), `country` (ISO 3166 alpha-2:
  the issuer's domicile for a stock, the fund's domicile for a fund; D-10), `region` (Canada, United States,
  International developed, Emerging markets, Global) and `market_cap_group` (Mega, Large, Mid, Small, Micro; D-19).
  Each value carries its basis: `override` (the user's active override), `provider` (type only, for now) or
  `default`; no value -> "Unclassified" with the flag `missing_metadata`, never dropped.
- **Defaults.** By the effective type:

  | Type | Sector | Industry | Asset class | Market-cap group |
  | --- | --- | --- | --- | --- |
  | stock | - | - | Equity | - |
  | reit | Real Estate | REIT | Real estate | - |
  | etf, fund | Multi-sector fund | Fund | from the sector: Fixed income, Commodity, Cash, else Equity | Fund |
  | cash_equivalent | Cash | Cash | Cash | Cash |
  | gic | Fixed income | GIC | Fixed income | GIC |
  | NULL | - | - | - | - |

  Country: the listing's (TSX, TSXV, NEO, CSE -> CA; a US exchange -> US; a GIC -> CA). Region: the `region`
  override (exposure region, D-10, e.g. XEF -> International developed), else from the country: CA Canada, US
  United States, a developed market (AT AU BE CH DE DK ES FI FR GB HK IE IL IT JP NL NO NZ PT SE SG)
  International developed, any other Emerging markets.
- **Overrides** (`core.security_overrides`, FR-5, AC-13): (security, field, value, reason), one active per user,
  security and field; a new one supersedes it, removing one sets `superseded_at` (NFR-3), and the default or
  provider value returns. Only securities in the user's ledger. The provider's type in `core.securities` is never
  changed by an override, so the original stays visible next to it.
- **Allocation** (`GET /api/allocation?scope=`): current market value in CAD per bucket for each dimension (sector,
  industry, asset class, market-cap group, country, region, trading currency, broker, account type, security), as a
  share of the scope's total. Cash counts: each positive balance at its currency's current rate, as sector, industry,
  asset class and market-cap group Cash, its currency, and the country and region of its currency (CAD Canada, USD
  United States, EUR International developed); a negative balance (margin) is left out and listed. A managed
  account is one line (D-14): asset class Managed portfolio, sector Multi-sector fund, every other look-through
  dimension "Managed portfolio". A position without a market value is left out and counted, never shown as 0.
  The chart is ranked horizontal bars beside the table, in one hue, rather than the PRD's pie or donut: up to 15
  sector buckets cannot be told apart as slices, and bars on one baseline compare exactly. EUR cash takes the
  country code EU.
- **Concentration.** Largest single security and top 10 securities as shares of the total (a managed account is
  one line; cash is not a security).
- **Targets** (`core.allocation_targets`, FR-11): per user, for sector, asset class, region and currency, a set of
  (bucket, target %) replaced as a whole. They apply to every scope. A dimension with targets gets, per bucket:
  target % (0 when not set), variance (pp) = actual - target, variance ($) = value - target x total. Targets that do
  not sum to 100% are shown and flagged `targets_not_100`, not rescaled.

### D-43 Classification by hand: bulk editor and CSV
Proposed 2026-12-01 for M7 from Oliver's answer to Q-25 (1); confirmed 2026-12-01 (#109).
- **No metadata provider.** Sector, industry, country and market cap are entered by the user. Checked: EODHD
  (installed plugin, free key) answers 403 for fundamentals on the free plan (prices and FX work, 20 calls a day);
  Yahoo's quoteSummary needs a browser session (D-42). Finnhub, FMP and Alpha Vantage were not evaluated: with at
  most about 50 securities per user, typing three fields per stock is less work than another API key and cache. A
  provider can still fill the same fields later, below the user's overrides (basis `provider`).
- **Bulk editor** (route `#/classifications`, linked from Diversification as "Edit classifications"): every security
  of the user's ledger (held now or before) in one table, a column per field (type, sector, industry, asset class,
  country, region, market-cap group). Overrides bold, unclassified fields flagged, edited cells marked. A changed
  cell becomes the user's override; an emptied overridden cell removes it (the default returns); a value equal to
  what applies is no change. One reason for the whole save. A GIC's type stays locked (D-26).
- **Batch save** (`POST /api/overrides/classification/batch`): all or nothing in one transaction; each set value
  supersedes the active override of its field exactly as a single override does (NFR-3); a value equal to the active
  override, or a removal with none, is unchanged. One invalid change rejects the batch with every problem by index.
- **CSV** (`GET /api/classifications/csv`, `POST /api/classifications/csv`): the export has `security_id, symbol,
  exchange, name` and one column per field with the value that applies now (empty when unclassified). Reading an
  edited file saves nothing: it returns the changes to review (loaded into the editor's cells) and the problems by
  line. A row is found by `security_id`, else by a symbol that is unique among the user's securities; a field column
  left out changes nothing; other columns are ignored and listed; a line with any invalid cell yields no change; a
  quoting error rejects the whole file. Cells starting with `= + - @` are exported with a leading `'` (CSV injection)
  and read back without it. The file goes through JSON (D-33), at most 64 KB.
- RLS as everywhere (D-1): another user's security is "not a security in your ledger", in the batch and in a file.

### D-44 Reconciliation in M8
Proposed 2026-12-02 for M8 (issues #42-#47); confirmed by Oliver 2026-12-03 (Q-26).
- **Snapshot files go through the import flow.** A holdings file is uploaded on the Imports page like an activity
  export; the importer recognises it by its shape (Questrade: an XLSX with sheets Balances and Positions;
  Wealthsimple: a CSV whose header starts with `Account Name`) and stages it as a batch of kind `snapshot`, so the
  original is kept (D-12), a duplicate file is rejected (D-8), untracked accounts are skipped (D-22) and the
  preview shows every line before commit. Securities are placed by the same rules and commit step as activity
  rows (D-15, D-37).
- **One staged row per line.** A position line is (account, as-of, security, quantity, and the broker's price,
  book and market value as information); a cash line is (account, as-of, currency, amount). A Questrade Balances
  row gives one cash line per currency (`Cash in CAD`, `Cash in USD`), so its spreadsheet row is staged twice, with
  the sheet, row and currency in `raw` (NFR-2). Row numbers run through the file: Balances lines first, then
  Positions.
- **Check of the parse.** Per account and currency: cash + the positions' market value vs the broker's total
  (Questrade `Total Equity in CAD/USD`) within 0.05, else a warning on that account's lines. Wealthsimple has no
  total. A tracked account of the broker missing from the file is reported in the batch counts
  (`not_in_snapshot`), not as a row.
- **Commit** writes one `broker_snapshots` row per account and as-of date with its lines; a newer snapshot of the
  same account and day supersedes the older one (kept, NFR-3). Two lines of one security are added together.
- **Comparison** replays the whole ledger to the as-of date with no market data (quantities and cash only) and
  compares the snapshot's account; book value is never compared (D-23).
- **Accepting a difference** stores the note with the delta it was accepted at. It holds only while the delta is
  the same: importing the missing history or a correction changes the delta, and the line is unresolved again
  rather than silently "reconciled" (NFR-4). Removing an acceptance supersedes it.
- **Opening positions** (D-24) are a third kind of upload, `opening`, recognised by the CSV's header: the rows commit
  as TRANSFER_IN with origin `opening_balance` (a position at quantity x price, or without a price at the day's
  market value, labelled estimated, D-31; cash at its amount), and a later file for the same account voids the
  earlier opening rows instead of being matched as duplicates. No form for typing them in: the CSV is enough.
- **Manual snapshots** (`POST /api/snapshots`) are typed in from a statement: securities from the user's ledger with
  their quantity, cash per currency; they supersede like imported ones.
- **History checks** (`history_gap_start`, `negative_holding`) are computed on request from the replayed ledger and
  shown on the Accounts page; nothing is stored, so nothing can go stale.

### D-45 On a server in the home network: HTTPS with a public certificate by DNS-01
Approved by Oliver 2026-12-08 (he owns a domain in Route 53). The app may run on a server in the home network that
is not reachable from the internet; it is then served over HTTPS as D-34 requires.
- **A public certificate, no private CA.** Caddy obtains a Let's Encrypt certificate for `SITE_HOST` (a name in the
  user's own domain) by the ACME DNS-01 challenge: it writes `_acme-challenge.<SITE_HOST>` as a TXT record in
  Route 53, Let's Encrypt reads it, Caddy deletes it, and renews the same way. Let's Encrypt never connects to the
  server, and every device already trusts the chain (ISRG Root X1 -> Let's Encrypt intermediate -> the leaf), so
  nothing is installed on the devices. Caddy's own CA (`tls internal`) was the alternative: no outside service, but
  its root must be trusted on every device.
- **The name is public, the server is not.** Certificates are logged in Certificate Transparency, so `SITE_HOST`
  should not identify the user. The name resolves to the server's LAN address, in Route 53 or only in the router's
  DNS.
- **Opt in, localhost unchanged.** `docker-compose.lan.yml`, enabled with `COMPOSE_FILE` in `.env` so every make
  target uses it: web is built as target `lan` (Caddy 2.11.9 with `caddy-dns/route53` v1.6.3, `Caddyfile.lan`),
  published on `WEB_BIND:443` and `WEB_BIND:80` (redirect only) instead of `127.0.0.1:WEB_PORT`, keeps its
  certificate in the volume `caddy_data`, sends HSTS, and the API sets `COOKIE_SECURE=true`. HTTP/3 is off, as only
  TCP 443 is published. The default target, `make e2e` and `make backup-test` are unchanged.
- **Bound to the LAN address.** Docker's published ports bypass host firewalls such as ufw, so web listens on
  `WEB_BIND`, never on all interfaces, and the router forwards nothing to it.
- **Outgoing requests from web.** In this setup web also reaches Let's Encrypt and Route 53 (through `edge`), in
  addition to market-data's providers (D-39). The AWS key belongs to an IAM user allowed only TXT changes to
  `_acme-challenge.*` in the one hosted zone.

## Open questions

None.
