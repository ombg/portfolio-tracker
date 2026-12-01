# questrade/synthetic_income

Synthetic Questrade activity export (D-20) for AC-9 (`services/web/e2e/ac9-income.spec.ts`, user G). Two accounts and
two synthetic payers whose closes and dividends are recorded in `testdata/market/e2e`:

- `QZIN.TO` (CAD), TFSA 94000001: 100 bought at 20.00 on 2024-11-01; quarterly dividends 0.25, raised to 0.30;
  ex-dates 2024-12-13, 2025-03-14, 2025-06-13, 2025-09-12; closes 20.00, 21.00, 21.90 and 22.00 (2025-11-27).
- `ZZIN` (USD), margin 94000002: 10 bought at 100.00 USD on 2025-05-01 at the broker's rate 1.38 (book value 1,380.00
  CAD); quarterly dividends 0.50 with 15% non-resident tax withheld (its own row, linked to the dividend); ex-dates
  2025-05-23, 2025-08-22, 2025-11-07; latest close 110.00 (2025-11-26, NYSE closed on the 27th).

Bank of Canada USD rates (`FXUSDCAD`, shared with AC-12): 2025-06-09 1.3650, 2025-06-10 1.3700, 2025-11-26 1.4010,
2025-11-27 1.4000. The e2e clock is 2025-11-27 22:00 UTC.

## Payments (calculations.md, Income; D-41)

| Pay date | Security | Gross | Withholding | Net | CAD |
| --- | --- | --- | --- | --- | --- |
| 2024-12-31 | QZIN | 25.00 | 0 | 25.00 | 25.00 |
| 2025-04-01 | QZIN | 25.00 | 0 | 25.00 | 25.00 |
| 2025-06-10 | ZZIN | 5.00 USD | 0.75 | 4.25 | x 1.37 = 6.85 / 1.0275 / 5.8225 |
| 2025-07-02 | QZIN | 25.00 | 0 | 25.00 | 25.00 |
| 2025-09-10 | ZZIN | 5.00 USD | 0.75 | 4.25 | unknown: no Bank of Canada rate within a week (left out, counted) |
| 2025-09-30 | QZIN | 30.00 | 0 | 30.00 | 30.00 |
| 2025-11-26 | ZZIN | 5.00 USD | 0.75 | 4.25 | x 1.401 = 7.005 / 1.05075 / 5.95425 |

- Trailing 12 months (after 2024-11-27) = all time: gross 105 + 13.855 = 118.86, withholding 2.08, net 116.78; one
  payment left out.
- By year: 2024 25.00 (1 payment); 2025 gross 93.86, withholding 2.08, net 91.78 (6 payments, one left out).
- By quarter: 2024-Q4, 2025-Q2, 2025-Q3, 2025-Q4.
- Top holdings, share of trailing net 116.77675: QZIN 105.00 = 89.92%, ZZIN 11.77675 = 10.08%.

## Estimates

| | QZIN | ZZIN |
| --- | --- | --- |
| Ex-dates in the year to the latest | 4 -> 4 a year | 3 -> 4 a year (a tie goes to the more frequent) |
| Forward income | 100 x 0.30 x 4 = 120.00 | 10 x 0.50 x 4 = 20 USD x 1.40 = 28.00 |
| Market value | 100 x 22 = 2,200.00 | 10 x 110 x 1.40 = 1,540.00 |
| Forward yield | 5.45% | 1.82% |
| Trailing yield | (0.25 x 3 + 0.30) / 22 = 4.77% | 1.50 / 110 = 1.36% |
| Yield on cost | 120 / 2,000 = 6.00% | 28 / 1,380 = 2.03% |
| Lag ex-date to payment | 18, 18, 19, 18 -> 18 days | 18, 19, 19 -> 19 days |
| Schedule (ex-date / pay date) | 2025-12-12 / 12-30, 2026-03-12 / 03-30, 06-12 / 06-30, 09-12 / 09-30 | 2026-02-07 / 02-26, 05-07 / 05-26, 08-07 / 08-26, 11-07 / 11-26 |

Total forward income 148.00; forward yield 148 / 3,740 = 3.96%; yield on cost 148 / 3,380 = 4.38%.
