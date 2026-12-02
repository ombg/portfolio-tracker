"""Writes the synthetic Investment Summary for the AC-5 e2e test (D-20: every account, symbol and amount is invented):
InvestmentSummary_20251127.xlsx, sheets Balances and Positions with numeric cells, as in the real file.
    docker run --rm -v "$PWD":/w -w /w pt-importer-test python make_inputs.py
"""

from openpyxl import Workbook

TFSA = "96000001"
wb = Workbook()
ws = wb.active
ws.title = "Balances"
ws.append(["Account Number", "Account Type", "FX Rate", "Cash in CAD", "Cash in USD", "Cash in CAD Combined",
           "Market Value in CAD", "Market Value in USD", "Market Valuein CAD Combined", "Total Equity in CAD",
           "Total Equity in USD", "Total Equity in CAD Combined"])
# Cash 2,500 CAD; positions 100 x 21 + 55 x 11 = 2,705; total equity 5,205.
ws.append([TFSA, "Individual TFSA", 1.4, 2500.0, 0, 2500.0, 2705.0, 0, 2705.0, 5205.0, 0, 5205.0])
ws = wb.create_sheet("Positions")
ws.append(["Equity Symbol", "Equity Description", "Account Number", "Currency", "Cost Basis", "Asset Class",
           "Quantity", "Cost Per Share", "Position Cost", "Market Price", "Market Value", "Profit And Loss",
           "% Return", "% of Portfolio"])
ws.append(["QZRC", "SYNTHETIC RECONCILED ETF", TFSA, "CAD", "BK", "ETF", 100, 20.0, 2000.0, 21.0, 2100.0, 100.0,
           0.05, 0.4])
# The planted difference: the broker holds 55 QZRB, the ledger 50 (five shares bought outside the export).
ws.append(["QZRB", "SYNTHETIC RECORD BANK", TFSA, "CAD", "BK", "STK", 55, 10.0, 550.0, 11.0, 605.0, 55.0, 0.1,
           0.12])
wb.save("InvestmentSummary_20251127.xlsx")
