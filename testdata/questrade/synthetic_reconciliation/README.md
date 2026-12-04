# questrade/synthetic_reconciliation

Synthetic Questrade files (D-20) for AC-5: `services/web/e2e/ac5-reconciliation.spec.ts`, user I. The e2e clock is
2025-11-27.

- `activities.csv`: TFSA 96000001: deposit 5,000 CAD; buy 100 QZRC.TO at 20 (-2,000); buy 50 QZRB.TO at 10 (-500).
  Ledger on 2025-11-27: QZRC 100, QZRB 50, CAD cash 2,500.
- `InvestmentSummary_20251127.xlsx` (written by `make_inputs.py`): the broker's snapshot of the same account on
  2025-11-27: QZRC 100, QZRB **55**, cash CAD 2,500 and USD 0; total equity 2,500 + 2,100 + 605 = 5,205 CAD (no
  parse warning).

| Line | Broker | Ledger | Difference (ledger - broker) | Status |
| --- | --- | --- | --- | --- |
| QZRB | 55 | 50 | -5 | Quantity differs (the planted difference) |
| QZRC | 100 | 100 | - | Matched |
| Cash CAD | 2,500 | 2,500 | - | Matched |
| Cash USD | 0 | 0 | - | Matched |

Result: 1 difference, 3 matched; after accepting QZRB with a note: "Reconciled (1 accepted)".
