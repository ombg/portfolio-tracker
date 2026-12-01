# questrade/synthetic_performance

Synthetic Questrade activity export (D-20) for AC-6 and AC-7 (`services/web/e2e/ac6-performance.spec.ts`, user F).
Two accounts and one synthetic ETF, `QZPF.TO`, whose recorded closes (`testdata/market/e2e`) are 10.00 on every
weekday from 2024-01-02 to 2024-06-28, 11.00 from 2024-07-02 to 2025-05-30 and 12.10 from 2025-06-02 to 2025-11-27.
The e2e clock is 2025-11-27 22:00 UTC, so today is 2025-11-27 and every close is at most 3 days old (nothing is
stale, no data-quality flag).

| Date | Account | Row | Cash after |
| --- | --- | --- | --- |
| 2024-01-02 | 93000001 TFSA | deposit 1000; buy 100 QZPF @ 10 | 0 |
| 2025-02-03 | 93000002 margin | deposit 2000; buy 100 QZPF @ 11 | 900 |
| 2025-03-03 | 93000001 TFSA | deposit 550; buy 50 QZPF @ 11 | 0 |
| 2025-08-01 | 93000002 margin | withdrawal 500 | 400 |

## Values on 2025-11-27 (CAD)

| Scope | Value | Net contributions | Gain |
| --- | --- | --- | --- |
| TFSA (= registered) | 150 x 12.10 = 1,815.00 | 1000 + 550 = 1,550.00 | 265.00 |
| Margin (= non-registered) | 100 x 12.10 + 400 = 1,610.00 | 2000 - 500 = 1,500.00 | 110.00 |
| All accounts | 3,425.00 | 3,050.00 | 375.00 |

## Time-weighted return (calculations.md)

Values only move when the close steps (2024-07-02 and 2025-06-02); flows happen at the close of the day they buy, so
those days have r = 0.
- TFSA: 2024 = 1100 / 1000 - 1 = 10.00%; YTD 2025 = 1815 / 1650 - 1 = 10.00%; since inception 1.1 x 1.1 - 1 = 21%
  over 696 days (2024-01-02 to 2025-11-27), annualised 1.21^(365/696) - 1 = 10.51%.
- Margin: YTD = since inception = (1210 + 900) / 2000 - 1 = 5.50% (on 2025-08-01 the withdrawal leaves 1610 and the
  value is 1610: r = 0); not annualised (less than a year).
- All accounts: 2024 = 10.00%; YTD: on 2025-06-02 V = 1815 + 2110 = 3925 after 1650 + 2000 = 3650, so
  3925 / 3650 - 1 = 7.53%; since inception 1.1 x 1.075342 - 1 = 18.29%, annualised 9.21%.

## Money-weighted return (calculations.md; solved to 40 digits by bisection)

- TFSA: since inception -1000 (2024-01-02), -550 (2025-03-03), +1815 (2025-11-27), annual rate 11.05%; 2024: -1000,
  +1100 (2024-12-31) = 10.00%; YTD: -1100 (2025-01-01, the value carried in), -550, +1815 = 10.69% for the period.
- Margin: -2000 (2025-02-03), +500 (2025-08-01), +1610 = 6.09% for the period (YTD and since inception).
- All accounts: since inception -1000, -2000, -550, +500, +3425 = 9.75% a year; YTD -1100, -2000, -550, +500, +3425
  = 8.69% for the period; 2024 = 10.00%.
