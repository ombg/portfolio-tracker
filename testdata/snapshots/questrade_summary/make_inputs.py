"""Writes the synthetic Questrade Investment Summary fixture (D-20: every account, symbol, name and amount is
invented). The rows below are the source of truth; numbers are numeric cells (floats and ints), as in the real file.
Run inside the importer test image:
    docker run --rm -v "$PWD":/w -w /w pt-importer-test python make_inputs.py
Row numbers in expected/*.json are staged row numbers: the Balances cash lines first (two per Balances row, CAD then
USD), then one per Positions row.
"""

from openpyxl import Workbook

TFSA, FHSA, RRSP, RESP = "90000001", "90000002", "90000003", "90000004"  # RRSP is not tracked (D-22)

BALANCES_HEADER = ["Account Number", "Account Type", "FX Rate", "Cash in CAD", "Cash in USD", "Cash in CAD Combined",
                   "Market Value in CAD", "Market Value in USD", "Market Valuein CAD Combined", "Total Equity in CAD",
                   "Total Equity in USD", "Total Equity in CAD Combined"]
BALANCES = [
    # cash + market value = total equity per currency; RESP's CAD total is 1.00 off on purpose (warning).
    [TFSA, "Individual TFSA", 1.4, 1234.56, 10.5, 1249.26, 2600, 1600.0, 4840.0, 3834.56, 1610.5, 6089.26],
    [RRSP, "Individual RRSP", 1.4, 100.0, 0, 100.0, 0, 0, 0, 100.0, 0, 100.0],
    [FHSA, "Individual FHSA", 1.4, 0, 0, 0, 515.25, 0, 515.25, 515.25, 0, 515.25],
    [RESP, "Individual family RESP", 1.4, 46.92, 0.5, 47.62, 253.08, 124.5, 427.38, 301.0, 125.0, 476.0],
]
POSITIONS_HEADER = ["Equity Symbol", "Equity Description", "Account Number", "Currency", "Cost Basis", "Asset Class",
                    "Quantity", "Cost Per Share", "Position Cost", "Market Price", "Market Value", "Profit And Loss",
                    "% Return", "% of Portfolio"]
POSITIONS = [
    ["QZGR", "SYNTHETIC GROWTH ETF", TFSA, "CAD", "BK", "ETF", 100, 25.1, 2510.0, 26, 2600.0, 90.0, 0.0359, 0.42],
    ["ZZUS", "ZEDCO SYNTHETIC INC", TFSA, "USD", "BK", "STK", 10, 150.0, 1500, 160.0, 1600, 100.0, 0.0667, 0.37],
    ["QZRR", "SYNTHETIC RRSP CO", RRSP, "CAD", "BK", "STK", 5, 10.0, 50.0, 11.0, 55.0, 5.0, 0.1, 0.01],
    ["QZBD.UN", "SYNTHETIC BOND TRUST UNITS", FHSA, "CAD", "BK", "ETF", 50, 10.0, 500, 10.305, 515.25, 15.25, 0.0305,
     0.08],
    ["QZFI", "SYNTHETIC FIXED INCOME POOL", RESP, "CAD", "BK", "Fixed income", 12.3456, 20.0, 246.91, 20.5, 253.08,
     6.17, 0.025, 0.04],
    ["ZZAD", "ZZ SYNTHETIC ADR", RESP, "USD", "BK", "ADR", 3, 40.0, 120, 41.5, 124.5, 4.5, 0.0375, 0.03],
]
ALLOC_HEADER = ["Asset Type", "Allocation Percent", "Market Value (CAD Combined)"]

wb = Workbook()
ws = wb.active
ws.title = "Balances"
for r in [BALANCES_HEADER, *BALANCES]:
    ws.append(r)
ws = wb.create_sheet("Positions")
for r in [POSITIONS_HEADER, *POSITIONS]:
    ws.append(r)
for name in ("AllocationsOwnedSD", "SecuritiesOwnedSD", "AllocationsOwnedPIQ", "SecuritiesOwnedPIQ"):
    ws = wb.create_sheet(name)  # broker summaries the parser ignores
    ws.append(ALLOC_HEADER)
    ws.append(["Equity", 1.0, 100.0])
wb.save("input/InvestmentSummary_20251128.xlsx")
