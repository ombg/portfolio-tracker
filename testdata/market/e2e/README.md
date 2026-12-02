# market/e2e

Recorded provider responses for the e2e stack (`docker-compose.e2e.yml`, `MARKET_DATA_PROVIDER=fixture`, clock fixed
at 2025-11-27 22:00 UTC, D-39). Same layout and transport as `../recorded` (`<host>/<url path>.json`, query string
ignored, a missing file answers Yahoo's 404 "not found"), kept apart so the market-data unit tests and the browser
tests do not depend on each other's files. Everything is synthetic (D-20).

Used by `ac12-market-data.spec.ts` with `questrade/synthetic_market` (user E):

| Yahoo symbol | Closes | At the fixed clock |
| --- | --- | --- |
| `QZMK.TO` | 2025-06-03 25.00 ... 2025-11-27 27.50 | fresh (TSX closed on the 27th at 16:00 Toronto) |
| `QZST.TO` | ... 2025-11-21 11.00 | stale (older than the latest TSX close, D-3) |
| `ZZMU` | 2025-06-10 100.00 ... 2025-11-26 110.00 | fresh (NYSE closed for US Thanksgiving on the 27th) |
| `QZNP.TO` | no file: not found | "No price" until a price override |

Used by `ac6-performance.spec.ts` with `questrade/synthetic_performance` (user F): `QZPF.TO`, a close on every
weekday from 2024-01-02 to 2025-11-27 (10.00, then 11.00 from 2024-07-02, then 12.10 from 2025-06-02), so its
daily values are never stale (D-40).

Used by `ac9-income.spec.ts` with `questrade/synthetic_income` (user G), each with dividend events:

| Yahoo symbol | Closes | Dividends (ex-date, per share) |
| --- | --- | --- |
| `QZIN.TO` | 2024-11-01 20.00, 2025-06-02 21.00, 2025-11-26 21.90, 2025-11-27 22.00 | 2024-12-13, 2025-03-14, 2025-06-13 0.25; 2025-09-12 0.30 |
| `ZZIN` | 2025-05-01 100.00, 2025-11-25 109.00, 2025-11-26 110.00 | 2025-05-23, 2025-08-22, 2025-11-07 0.50 USD |

Used by `ac10-diversification.spec.ts` with `questrade/synthetic_diversification` (user H), each with an
`instrumentType` that classifies the security (D-42):

| Yahoo symbol | instrumentType | Closes |
| --- | --- | --- |
| `QZDV.TO` | ETF | 2025-01-03 20.00, 2025-06-02 22.00, 2025-11-27 25.00 |
| `QZBN.TO` | EQUITY | 2025-01-03 30.00, 2025-06-02 35.00, 2025-11-27 40.00 |
| `ZZDV` | EQUITY | 2025-01-03 100.00, 2025-06-02 120.00, 2025-11-26 150.00 USD |

`QZDX.TO` has no file: "No price", left out of the allocation.

Bank of Canada `FXUSDCAD`: 2025-06-09 1.3650, 2025-06-10 1.3700, 2025-11-26 1.4010, 2025-11-27 1.4000. The other e2e
users' symbols (QZHG.TO, ZZHU, ...) have no file, so their holdings show "No price" (AC-8 expectations).
