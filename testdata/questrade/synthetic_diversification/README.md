# questrade/synthetic_diversification

Synthetic Questrade activity export (D-20) for AC-10, AC-11 and AC-13 (classification):
`services/web/e2e/ac10-diversification.spec.ts`, user H. Closes are recorded in `testdata/market/e2e`; the e2e clock is
2025-11-27 22:00 UTC and the latest Bank of Canada USD rate is 1.4000.

| Holding | Account | Recorded | Type (chart `instrumentType`) | CAD now |
| --- | --- | --- | --- | --- |
| QZDV.TO 100 | TFSA 95000001 | close 25.00 (2025-11-27) | ETF -> etf | 2,500.00 |
| QZBN.TO 50 | TFSA | close 40.00 (2025-11-27) | EQUITY -> stock | 2,000.00 |
| QZDX.TO 10 | TFSA | no file: no price | - | left out (no price) |
| ZZDV 10 | margin 95000002 | close 150.00 USD (2025-11-26) | EQUITY -> stock | 10 x 150 x 1.40 = 2,100.00 |
| Cash CAD | TFSA | 5,000 - 2,000 - 1,500 - 100 | | 1,400.00 |
| Cash USD | margin | 2,000 - 1,000 = 1,000 USD | | x 1.40 = 1,400.00 |

Total 9,400.00 (calculations.md, Diversification; D-42).

| Sector | Before overrides | After QZBN -> Financials | Target | Variance after |
| --- | --- | --- | --- | --- |
| Cash | 2,800.00 29.79% | 2,800.00 29.79% | 20% | +9.79 pp, +920.00 |
| Multi-sector fund (QZDV, ETF default) | 2,500.00 26.60% | 2,500.00 26.60% | 40% | -13.40 pp, -1,260.00 |
| Financials | - | 2,000.00 21.28% | 30% | -8.72 pp, -820.00 |
| Unclassified (stocks without a sector) | 4,100.00 43.62% | 2,100.00 22.34% | 0% | +22.34 pp, +2,100.00 |

Targets add up to 90%: flagged. Region: Canada 5,900.00 62.77% (QZDV, QZBN, CAD cash), United States 3,500.00 37.23%
(ZZDV, USD cash); with QZDV's exposure region set to International developed: United States 3,500.00 37.23%,
Canada 3,400.00 36.17%, International developed 2,500.00 26.60%. Currency: CAD 5,900.00, USD 3,500.00.
Concentration: largest QZDV 26.60%; top 10 = 6,600 / 9,400 = 70.21% of 3.
