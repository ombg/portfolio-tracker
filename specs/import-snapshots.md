# Import: broker snapshots (holdings files)

Implements: FR-4 reconciliation input, AC-5. Decisions: D-11, D-20, D-22, D-44.
Parsers: `services/importer/importer/parsers/snapshots/{questrade.py,wealthsimple.py}` (`questrade-summary`,
`wealthsimple-holdings`, version 1), recognised by shape (`detect`). Real samples are private (`data/`).

## Common rules
- Output per file: one `broker_snapshots` row per **tracked** account (matched on account number) with
  `snapshot_lines` (security quantity lines and cash lines per currency). Rows whose account number matches no
  account of the user are skipped and reported as "not tracked: n accounts"; they never enter totals (D-22).
- `as_of`: from the file when present, else from the file name date, confirmed by the user in preview.
- Book value and market value from the broker are stored on the line as informational fields (`broker_book_value`,
  `broker_market_value`, currency) and shown next to the app's figures, but only quantity and cash are reconciled.
- Securities are resolved with the same alias rules as activity imports; the broker's exchange code (when given)
  is used to pick the listing and is saved as an alias.
- Snapshots are stored like any import: original file kept (D-12), preview before commit, duplicate file rejected.

### Staged line (D-44)
One staged row per line. `normalized`: `account_id`, `as_of`, `line` (`position` or `cash`), `security` (the same
shape as an activity row's, placed at commit by the same rules), `quantity` (positions), `cash` (cash lines),
`currency` (the position's price currency, or the cash currency), and for positions the broker's `broker_price`,
`broker_book_value`, `broker_market_value` with `value_currency` (information only, at most 8 decimals) and
`asset_class_hint` (the file's asset class or security type). Short positions and quantities <= 0 are row errors;
an unplaceable listing is `unknown_symbol` (fixed with a symbol rule, D-36). Untracked accounts give skipped rows
with `untracked_account` (D-22); with an account chosen at upload, other accounts' lines are `other_account`.

## Questrade: Investment Summary (XLSX)
File name `InvestmentSummary_YYYYMMDD.xlsx`; no as-of inside the file, so `as_of` = the name's date.

| Sheet | Used | Columns |
| --- | --- | --- |
| Balances | yes: cash lines | Account Number, Account Type, FX Rate, Cash in CAD, Cash in USD, Cash in CAD Combined, Market Value in CAD / USD / CAD Combined (header typo "Market Valuein" exists: match headers case- and space-insensitively), Total Equity in CAD / USD / CAD Combined |
| Positions | yes: security lines | Equity Symbol, Equity Description, Account Number, Currency, Cost Basis, Asset Class, Quantity, Cost Per Share, Position Cost, Market Price, Market Value, Profit And Loss, % Return, % of Portfolio |
| AllocationsOwnedSD, SecuritiesOwnedSD, AllocationsOwnedPIQ, SecuritiesOwnedPIQ | no | broker summaries for self-directed (SD) and Questwealth (PIQ); ignored |

- Cash lines: one per currency from `Cash in CAD` and `Cash in USD`; the "Combined" columns are ignored (computed).
  Row numbers run through the file: two cash lines per Balances row (CAD, then USD), then one per Positions row;
  `raw` has `sheet`, `row` (spreadsheet row) and, on a cash line, `currency`.
- `as_of` is the first `YYYYMMDD` in the file name; a file renamed without it is refused ("no as-of date").
- Positions: `Equity Symbol` has no exchange suffix; listing chosen from `Currency` (CAD -> TSX, `.UN` units
  included; USD -> US); fractional quantities occur in Questwealth accounts.
- `Asset Class` is `STK`, `ETF`, `ADR` for self-directed accounts and categories like "Fixed income" for Questwealth;
  stored as a metadata hint, not as the security's asset class.

## Wealthsimple: holdings report (CSV)
File name `holdings-report-YYYY-MM-DD.csv`. Last non-empty line is a footer `"As of YYYY-MM-DD HH:MM GMT-07:00"`,
which gives `as_of` (date in America/Toronto after converting the offset: 22:30 GMT-07:00 is the next day); without
it, the file name's date. Rows without an account number are not staged; row numbers are the file's lines.

| Column | Use |
| --- | --- |
| Account Name, Account Type | display only; the robo account can show its tax type here while the activities export shows a portfolio name, so match on number only |
| Account Classification | `Trade` = self-directed, `Managed` = robo; confirms `management` (D-14) |
| Account Number | match key (same value as `account_id` in the activities export) |
| Symbol, Exchange, MIC, Name | security; MIC (`XTSE` TSX, `XTSX` TSXV, `NEOE` NEO, `XCNQ` CSE, `XNYS`, `XNAS`, `BATS`, `ARCX`, `XASE` US) resolves the listing, else Exchange (TSX, NYSE, NASDAQ, BATS, ...); a `.TO` suffix is dropped |
| Security Type | `CURRENCY` rows are cash lines (Symbol = currency code, Quantity = amount); `EQUITY`, `EXCHANGE_TRADED_FUND` are positions |
| Quantity, Position Direction | quantity (LONG only in v1) |
| Market Price, Market Price Currency, Market Value, Market Value Currency | informational |
| Book Value (CAD), Book Value (Market) + their currency columns | informational |
| Market Unrealized Returns (+ currency) | ignored |

## Validation
- Per account and currency: cash + the positions' market value vs. the broker's total (Questrade `Total Equity in
  CAD` / `in USD`) within 0.05: warning `total_mismatch` on that account's lines in that currency; it checks the
  parse. An account with a line that failed to parse is not checked. Wealthsimple has no total.
- A tracked account missing from the file: reported in the batch counts (`not_in_snapshot`) at staging (D-44).
