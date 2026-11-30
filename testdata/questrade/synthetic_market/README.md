# questrade/synthetic_market

Synthetic Questrade activities export for the market-data acceptance test (AC-12, AC-13, `ac12-market-data.spec.ts`,
user E). Everything is invented (D-20). One account: 92000001 TFSA. Prices and rates come from
`testdata/market/e2e` with the e2e clock fixed at 2025-11-27 22:00 UTC.

Worked by hand (`specs/calculations.md`, `specs/market-data.md`):

| Security | Qty | Book value | Book (CAD) | Price | Market value (CAD) | Unrealized | Weight |
| --- | --- | --- | --- | --- | --- | --- | --- |
| QZMK (TSX) | 20 | 500.00 CAD | 500.00 | 27.50 close 2025-11-27 | 550.00 | 50.00 | 56.82% |
| QZNP (TSX) | 4 | 200.00 CAD | 200.00 | none: "No price" | – | – | – |
| QZST (TSX) | 10 | 100.00 CAD | 100.00 | 11.00 close 2025-11-21, stale | 110.00 | 10.00 | 11.36% |
| ZZMU (US) | 2 | 200.00 USD | 274.00 (BoC 2025-06-10 1.37) | 110.00 USD close 2025-11-26 | 308.00 (x 1.40 BoC 2025-11-27) | 34.00 | 31.82% |

- Totals: market value 968.00 CAD excluding 1 position (QZNP); book value 1,074.00 CAD; cash 3,500.00 CAD and
  300.00 USD.
- Price override QZNP 52.50 on 2025-11-27: 210.00 (unrealized 10.00); total 1,178.00; weights 46.69%, 17.83%,
  9.34%, 26.15%. The status goes from Partial (1 without a price, 1 stale) to Stale (1 stale).
- FX override USD 1.50 on 2025-11-27: ZZMU 2 x 110 x 1.50 = 330.00 (unrealized 56.00); the June buy keeps the BoC
  rate of its own day (1.37). Removing either override brings the provider value back.
