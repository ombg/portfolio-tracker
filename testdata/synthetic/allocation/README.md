# synthetic/allocation

Golden fixture for `internal/allocation` (FR-11, D-42, D-14). Four accounts: TFSA (T) and Margin (N) at Questrade,
WS RRSP (W) at Wealthsimple, and a managed Robo RRSP (M) at Questrade. Values are CAD now. Nothing here comes from
real data (D-20).

| Line | Account | CAD | Notes |
| --- | --- | --- | --- |
| QZGR | T | 3,000.00 | broad ETF, region override Global |
| QZGR | N | 1,000.00 | same security: one security bucket of 4,000.00 |
| ZZUS | N | 2,500.00 | US stock, sector, industry and market-cap group unclassified |
| QZBK | W | 1,500.00 | stock classified by the user: Financials, Banks, Large |
| QZBD | W | 1,000.00 | bond ETF (Fixed income) |
| GIC1 | T | 500.00 | GIC |
| QZNP | T | - | no price: left out, listed |
| Robo portfolio | M | 1,000.00 | QZRB 800.00 + CAD cash 200.00 as one line (D-14); QZRX without a price left out, listed |
| Cash CAD | T | 200.00 | |
| Cash USD | N | 140.00 | 100.00 USD x 1.40 |
| Cash CAD | N | - | -50.00: margin, left out (D-42) |
| Cash EUR | W | - | no rate: left out |
| Cash USD | T | - | zero balance: not a line |

Total 10,840.00. Sector: Multi-sector fund 5,000.00 (QZGR 4,000 + Robo 1,000), Financials 1,500.00, Fixed income
1,500.00 (QZBD + GIC1; ties sort by name), Cash 340.00, Unclassified 2,500.00 (always last). Region: Global 4,000.00,
Canada 3,200.00 (QZBK, QZBD, GIC1, TFSA cash), United States 2,640.00 (ZZUS + USD cash), Managed portfolio 1,000.00.
Broker: Questrade 8,340.00, Wealthsimple 2,500.00. Account type: TFSA 3,700.00, NON_REGISTERED 3,640.00, RRSP
3,500.00. Concentration over the six securities and managed accounts (cash is not one): largest QZGR 4,000 /
10,840 = 36.9004%; top 10 = 10,500 / 10,840 = 96.8635%. Every dimension's buckets are in `expected.json`.

Targets (FR-11): sector Multi-sector fund 50%, Financials 10%, Fixed income 20%, Information Technology 10%, Cash 5%
(sum 95%: flagged `targets_not_100`, not rescaled); region Canada 40%, United States 30%, Global 30% (sum 100%).
Variance = share - target (e.g. Multi-sector fund 0.461255 - 0.50 = -0.038745, -3.87 pp) and value - target x
total (5,000 - 5,420 = -420.00). Information Technology has a target and no value: a bucket of 0.00 with variance
-10 pp and -1,084.00. A bucket without a target (Unclassified, Managed portfolio) has target 0.
