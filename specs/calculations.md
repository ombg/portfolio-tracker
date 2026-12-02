# Calculations

Implements: FR-7, FR-8, FR-9, FR-10, FR-11, NFR-2, NFR-4. Decisions: D-4, D-5, D-6, D-9, D-10, D-17.
All calculations live in `services/api/internal/calc` and run on `v_ledger` in trade-date order; within a day, rows
that add shares (BUY, DRIP, TRANSFER_IN, splits and positive legs) go before rows that remove them, so a same-day
buy and sell never looks like a sale without history; otherwise the source order. The receiving leg of a carried
group (internal transfer, symbol change, journal) waits for its giving leg, whatever their dates.
Every result carries `basis` metadata (price source + time, FX source + time, flags) so the UI can show it (NFR-2).

## Reporting scopes (PRD 4.1)
`all`, `registered`, `non_registered`, `broker:<id>`, `account:<id>`, `security:<id>`.
A scope is a set of accounts (plus, for security scope, one security). Registered and non-registered subtotals are
always returned alongside `all`.

## Holdings and average cost (per account; FR-7, FR-8)
Running state per (account, security): `qty`, `cost_native`, `cost_rc`.

| Event | qty | cost_native | cost_rc |
| --- | --- | --- | --- |
| BUY, DRIP | + q | + q*price + commission | + (q*price + commission) * fx_trade |
| SELL | - q | - q * avg_native | - q * avg_rc |
| TRANSFER_IN (in kind) | + q | + broker-reported value, else market value at date (carried cost if internal) | same in rc |
| TRANSFER_OUT (in kind) | - q | - q * avg_native | - q * avg_rc |
| SPLIT ratio k | * k | unchanged | unchanged |
| SPLIT delta n (quantity adjustment) | + n | unchanged | unchanged |
| SYMBOL_CHANGE | unchanged | unchanged | unchanged (same security, new symbol) |
| JOURNAL (CAD/USD side move) | unchanged (legs net to zero) | unchanged | unchanged |
| GIC BUY / redemption (D-26) | +/- principal units | at 1.00 per unit | at 1.00 per unit |
| RETURN_OF_CAPITAL | 0 | - amount | - amount * fx |
| MERGER / SPIN_OFF | per event cost allocation | | |

`avg = cost / qty`. Realized gain on SELL = proceeds - commission - q * avg (native and rc).

Native means the position's **book currency**: the currency its acquisitions were paid in (D-38). It is
usually the trading currency, but a US security bought in a CAD account (Wealthsimple settles in CAD) has book
currency CAD. An amount in another currency than the book currency converts with the row's `fx_rate_to_cad`; without
one the native cost becomes unknown (`fx_missing`) from that row on, quantity is still tracked. rc (CAD) cost: CAD
amounts as they are, other currencies times the row's `fx_rate_to_cad`; without one the rc cost is unknown
(`fx_missing`) until M4 supplies the Bank of Canada rate for that date. Unknown is null with the flag, never 0.
An in-kind TRANSFER_IN without a value (no `gross_amount`, not internal) makes the cost unknown (`cost_unknown`)
until M4 supplies the market value on that date (D-23, D-31: then labelled estimated).
SYMBOL_CHANGE legs on two security ids (the new ticker was already a separate security, D-37) move quantity and cost
from the old to the new security within the group. Income received per position = DIVIDEND, DISTRIBUTION and
INTEREST rows of that account and security, net of their WITHHOLDING_TAX rows, in rc.
Internal in-kind transfer carries cost from the source account. If qty would go negative: stop, flag
`negative_holding` for that account/security from that date (FR-4), and exclude its value rather than show it.

Aggregate security view: sum qty and cost across accounts; `avg = sum cost / sum qty`, labelled informational.

## Cash
Per account and currency, the sum of `net_amount` over `v_ledger`; a currency gets a cash line once a row moves
cash in it (in-kind transfers carry 0). The cash effects are: BUY -(gross+commission), SELL +net, DIVIDEND/INTEREST +net,
WITHHOLDING_TAX -, FEE - (a negative fee, i.e. a refund, adds cash), DEPOSIT +, WITHDRAWAL -, TRANSFER cash legs +/-, FX_CONVERSION legs in their own
currency. When the broker provides `net_amount`, it is authoritative for cash.

## Valuation (FR-6)
`market_value_rc = qty * price * fx(security currency -> rc)`. GICs: price 1.00 (principal, D-26). Price = user override > latest provider price
(while the override's day is at least as recent, D-39). FX = user override > Bank of Canada daily (history) / Yahoo
intraday (today); a ledger row's own broker rate wins over both (D-6). See `market-data.md` (Overrides). Missing price or FX: last known value
carried forward with flag `stale_price` / `stale_fx`; if none ever known, value is NULL and shown as "No price".

## Daily values (D-13, D-40)
Per account and day, from the account's first ledger row to yesterday (America/Toronto), in `daily_values` and
`daily_positions`; today is computed on read the same way with the current prices and rates. Code:
`services/api/internal/daily` (pure), cache and worker in `services/api/internal/performance`.
- Positions and cash are the replay's state after the day's last row (same order as above).
- A position's price on day d: the newest of (provider close with trade date <= d, the user's price override with
  date <= d); an override wins a tie (D-39). For today the newest provider price may be intraday. A price more than
  5 days older than d flags `stale_price`. No close or override at all: the last trade price in the ledger on or
  before d (BUY, SELL, DRIP price; TRANSFER gross value / quantity), source `trade`, flag `trade_price`; none at
  all: the position is left out and the day is flagged `no_value`. GICs: 1.00 (D-26).
- A currency's rate to CAD on day d: the newest of (Bank of Canada daily rate <= d, FX override <= d), override wins
  a tie; more than 7 days old flags `stale_fx`; none at all leaves the position or cash out with flag `fx_missing`.
  For today the newest provider rate may be intraday.
- `market_value_rc` = sum of quantity x price x rate over the valued positions; `cash_rc` = each currency's balance x
  its rate. `V_d = market_value_rc + cash_rc`. A position with `negative_holding` is left out (flag kept).
- Flows of the account on day d, `F_d` (CAD): DEPOSIT, WITHDRAWAL and GRANT at `net_amount`; TRANSFER_IN (+) and
  TRANSFER_OUT (-) at their cash `net_amount` plus, in kind, the broker's value (`gross_amount`, D-23), else the
  shares' value on d as above. Both legs of an internal transfer (counterparty set) use the shares' value on d, so
  the legs cancel in a scope holding both accounts on the same day (D-4, D-27). A receiving leg dated before its
  giving leg counts on the giving leg's day, when the replay moves the shares. Opening positions are TRANSFER_IN
  rows and so flows (D-24). Rows are converted with their broker rate, else the rate of their day.
- `income_rc` (DIVIDEND, DISTRIBUTION, INTEREST, WITHHOLDING_TAX net) and `fees_rc` (FEE net) are recorded for
  display; they are already in cash and are not flows (D-21).
- A scope's day is the sum over its accounts; its flags are the union. A day missing from the cache (it should not
  happen) counts as empty with the flag `not_computed`, never silently.

## Time-weighted return (FR-9, D-4)
For a scope and a period [start, end] of days:

```
r_d  = V_d / (V_{d-1} + F_d) - 1          (flows at the start of the day)
TWR  = prod_{d in period} (1 + r_d) - 1
annualised (period > 365 days) = (1 + TWR)^(365 / days) - 1
```

- `V_{start-1}` is the value at the end of the day before the period (0 before inception).
- Days where `V_{d-1} + F_d <= 0` are skipped (no capital at work).
- Weekends and holidays carry prices forward; r_d = 0 unless an FX rate moves.
- Periods: YTD (from 1 January, or inception), each completed calendar year with capital, since inception (from the
  first day with capital). Since inception is annualised when longer than 365 days, and labelled.
- Not available (with the reason) when the period has no day with capital.
- Each factor is rounded to 16 decimal places; results to 1e-6 are exact for the golden fixtures.
- Any day in the period with a flag -> `data_quality: degraded` with each flag and its number of days (D-40).
- Per security (D-4, D-40): per account and combined across the self-directed accounts (managed ones are
  account-level only, D-14), `r_d = (V_d + out_d) / (V_{d-1} + in_d) - 1` with V_d the position's value, `in_d` buys
  at cost with commission and shares arriving in kind (transfers, symbol changes, at the values of the account flows)
  at the start of the day, `out_d` sales net of commission, shares leaving in kind, income net of withholding and
  return of capital at its end, so selling the whole position is a return, not a division by nothing. Days without
  a position have no capital and are skipped. A transfer between two accounts of the combined line is left out of
  it. A day in the period with a held position without any value makes the period "not available" (`no_value`).
  The money-weighted return uses `-in_d`, `+out_d` and the end value. Code: `daily.SecurityFlows`,
  `performance.SecurityReport`.

## Money-weighted return (FR-9, D-5)
Cash flows from the investor's view: `-V_{start-1}` on the first day of a period that starts after inception, `-F_d`
for every day with a flow, `+V_end` on the last day. Solve

```
sum_i CF_i / (1 + r)^((d_i - d_0) / 365) = 0
```

Newton-Raphson from r=0.1, bisection fallback on [-0.9999, 10], in decimals to 1e-10. Not available if there are
fewer than 2 flows, all flows have one sign, or there is no root. Since inception and longer than 365 days the
annual rate r is reported (labelled annualised); otherwise the period's own return R, solved the same way with the
times as fractions of the period, `sum_i CF_i / (1 + R)^((d_i - d_0) / (d_end - d_0)) = 0`, so a short period stays
in range (D-40); d_end is the last cash flow (a position closed early ends with its sale).

## Income (FR-10, D-41)
- Paid income: one payment per DIVIDEND, DISTRIBUTION and INTEREST row (incl. GIC interest and securities-lending
  payments) on its trade date. Kind: interest; distribution (DISTRIBUTION, or DIVIDEND of an ETF, fund or REIT);
  dividend. gross = gross_amount, else net_amount; withholding = -withholding_tax (the tax rows attributed to it,
  D-37) + (gross - net_amount); net = gross - withholding. A WITHHOLDING_TAX row without `related_id` is a
  "withholding adjustment" line (gross 0, withholding = -net_amount). DRIP amount (q*price + commission) and shares
  come from the DRIP row in the dividend's group. RETURN_OF_CAPITAL rows are listed separately, not as income.
- CAD: the row's broker rate, else the Bank of Canada rate of the pay date (previous business day when none);
  without a rate the CAD amounts are null, flagged `fx_missing`, and every total counts the payments it leaves out.
- Groupings: month, quarter, year, account, security, currency (gross, withholding, net in CAD); trailing 12 months
  = pay dates in (today - 1 year, today]. Sector and region are in Diversification (M7), not in income. A managed account's payments are one line
  "<account> portfolio" (D-14).
- Concentration: share of trailing-12-month net income by security (the issuer; a GIC's issuer is its bank); top 10.
- Estimates (labelled "estimate"; open positions in self-directed accounts; provider per-share amounts by ex-date):
  - payments per year n = count of ex-dates in (latest - 1 year, latest], rounded to the nearest of 1, 2, 4, 12
    (a tie to the more frequent); no estimate when latest < today - 1.5 x 365/n days;
  - forward income = quantity x latest amount x n, to CAD at the current rate; forward yield = forward income /
    market value; trailing yield = sum of amounts with ex-date in (today - 1 year, today] / current price (same
    currency);
  - yield on cost = forward income / book value CAD ("historical personal metric");
  - GIC: forward income = principal (book value) x rate while its maturity is after today;
  - schedule, next 12 months: ex-dates latest + k x 12/n months (k >= 1) up to today + 1 year (only those after
    today), amount = quantity x latest amount; pay date = ex-date + median lag (the lower middle of an even
    count), where the lag of a past payment is the days from the latest ex-date on or before it (at most 45
    days); no lag known -> pay date null.

## Diversification (FR-11, D-9, D-10)
- Weights by current market value in rc (CAD), filtered by scope (`internal/allocation`, D-42). Lines: each open
  position of a self-directed account (market value as in Holdings); each positive cash balance at its currency's
  latest rate (CAD as is; no rate -> left out, `fx_missing`); each managed account as one line = its priced
  positions + its positive cash (D-14). A position without a price (`no_price`) and a negative balance
  (`negative_cash`) are left out and listed, never counted as 0. Total = the sum of the lines; share = bucket value
  / total, 6 places, half up.
- Dimensions: sector (GICS + fund buckets), industry, asset class, market-cap group (D-19), country (issuer or fund
  domicile), region, trading currency, broker, account type, security. A position takes its classification
  (D-42); cash is Cash in sector, industry, asset class and market-cap group, its currency, and the country and
  region of its currency (CAD -> CA, Canada; USD -> US, United States; EUR -> EU, International developed); a
  managed account is Multi-sector fund, Managed portfolio in every other look-through dimension, and its own
  broker and account type. In the security dimension one security's positions are one bucket, cash is "Cash" and a
  managed account is "<account> portfolio".
- Buckets: largest first, ties by name, "Unclassified" last with the flag `missing_metadata`; every dimension
  sums to the total (nothing dropped).
- Concentration: over the security dimension without cash: the largest bucket's share, and the share of the ten
  largest (their summed value / total).
- Targets (sector, asset class, region, currency; D-42): when a dimension has any, every bucket gets target
  (target % / 100; 0 when not set), variance share = share - target (x 100 = pp) and variance value = value -
  target x total, rounded to cents. A target bucket nothing is in yet is a bucket of 0. Targets whose sum is not
  100% are shown as entered and flagged `targets_not_100` with the sum.
