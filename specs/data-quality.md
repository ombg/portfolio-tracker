# Data quality and reconciliation

Implements: FR-4, NFR-4. Decisions: D-11. Owner: portfolio-api (`internal/quality`).

## Issues
Issues are computed, not stored by hand. Each is derived where its data is read: row issues at staging, price and
refresh issues by market data, reconciliation differences per snapshot (`internal/reconcile`), and the history
checks `history_gap_start` and `negative_holding` per account on request (`internal/quality`, `GET /api/quality`,
D-44). `core.quality_issues` is not used: a stored copy could go stale and look resolved (NFR-4).

| Kind | Detected when | Effect on display |
| --- | --- | --- |
| unknown_symbol | staged row cannot resolve a security | blocks commit of that row |
| duplicate_conflict | same natural key, different amounts | warning in preview |
| negative_holding | running quantity < 0 | position excluded, red badge on account |
| cash_difference | snapshot cash vs ledger cash beyond tolerance | badge on account, reconciliation shows delta |
| quantity_difference | snapshot quantity vs ledger beyond tolerance | same |
| missing_price | no price ever for a held security | value "No price", excluded from totals with a note |
| stale_price / stale_fx | per market-data rules | timestamp shown in amber |
| missing_metadata | no sector, region, asset class or currency | bucket "Unclassified" |
| refresh_failed | last run Failed or Partial | dashboard status card |
| dividend_share_mismatch | broker's "paid on n shares" differs from ledger quantity on record date (D-29) | badge on holding; points to missing history |
| transfer_awaiting_counterpart | internal transfer whose other leg is not imported yet (D-27) | listed on the imports page |
| history_gap_start | earliest transaction of an account is > 31 days after `opened_on` (D-24) | badge on account; suggests a fuller export or opening positions |

Rule: an unresolved issue is never displayed as zero, success or "reconciled" (NFR-4). Totals that exclude
something say so ("excludes 1 holding without a price").

## Reconciliation workflow (D-11)
1. User imports a broker holdings file (`specs/import-snapshots.md`) or enters a snapshot (account, as-of date,
   lines). Accounts in the file that the tracker does not know are skipped (D-22).
2. API replays the ledger to the as-of date (inclusive; `internal/reconcile`) and compares the account line by line:
   every security either side holds (a zero ledger quantity the snapshot does not list is no line) and every cash
   currency either side has; a currency the snapshot does not list counts as 0 there. Delta = ledger - snapshot.
3. Result per line: matched (|delta| within the tolerance) / quantity_difference / cash_difference /
   missing_in_ledger (the ledger holds none) / missing_in_snapshot (the snapshot does not list it).
4. User resolves by importing missing history, adding a correction (D-7), or accepting with a note.
   Accepted differences stay visible in the reconciliation history. An acceptance holds for the delta it was given
   at: when the ledger changes and the delta with it, the line is unresolved again and says it was accepted at
   another difference (NFR-4). A snapshot is "reconciled" only when every line is matched or accepted.

Default tolerances: quantity 0.0001, cash 0.01 of the currency; stored per account (`reconcile_qty_tolerance`,
`reconcile_cash_tolerance`).

## Opening positions (D-24, D-44)
Positions and cash held before an account's first exported activity, imported from a CSV on the Imports page (the
real file stays in `data/`, D-20). The importer recognises the file by its header and stages a batch of kind
`opening` (parser `<broker>-opening`, `importer/parsers/opening.py`): untracked account numbers are skipped (D-22),
bad lines are row errors, a position without a price gets the warning `estimated_cost`. Typing positions in one by
one in the UI is not offered: the CSV covers it. Format, with invented values:

```csv
account_number,date,kind,symbol,exchange,quantity,price,amount,currency,note
12345678,2021-01-15,position,ABC,TSX,100,20.00,,CAD,bought before history starts
12345678,2021-01-15,cash,,,,,12.34,CAD,cash left before history starts
```

- `kind = position`: TRANSFER_IN of `quantity` at `price` (cost = quantity x price; empty price -> estimated cost,
  D-31). `kind = cash`: cash TRANSFER_IN of `amount`. Both have `origin = 'opening_balance'`.
- Both are external flows on `date` (positions at cost, which equals market value on a purchase date).
- Symbols are as of `date`; later symbol changes apply normally.
- Re-importing the file replaces earlier opening rows of the same account (they are the only rows with that origin):
  the commit voids them (corrections, D-7; they stay stored) and inserts the new ones; rows are never matched as
  duplicates. The result reports `replaced`.
