"""Questrade Investment Summary (XLSX) as a broker snapshot (specs/import-snapshots.md, D-11, D-22, D-44).

Sheet Balances gives the cash lines (one per currency from `Cash in CAD` and `Cash in USD`) and the broker's totals;
sheet Positions gives the security lines. The file has no date inside: the as-of date is the file name's
(`InvestmentSummary_YYYYMMDD.xlsx`). Row numbers run through the file, Balances lines first; `raw` keeps the sheet,
the spreadsheet row and, for a cash line, its currency (NFR-2)."""

from __future__ import annotations

import io
import re
import warnings
from datetime import date
from decimal import Decimal
from typing import Any

from ..base import EXCHANGE_CURRENCY, ParseContext, ParseError, Row, RuleKeys
from ..questrade import ACCOUNT_TYPES, LISTED, _digits
from .common import (
    LineError, Work, cash, cell_text, check_totals, dec, finish, other_account, position, security, untracked,
)

FILE_DATE = re.compile(r"(?<!\d)(\d{4})(\d{2})(\d{2})(?!\d)")
BALANCES = {
    "account number": "account", "account type": "account_type", "cash in cad": "cash_cad", "cash in usd": "cash_usd",
    "total equity in cad": "total_cad", "total equity in usd": "total_usd",
}
POSITIONS = {
    "equity symbol": "symbol", "equity description": "description", "account number": "account",
    "currency": "currency", "asset class": "asset_class", "quantity": "quantity", "position cost": "cost",
    "market price": "price", "market value": "market_value",
}


def _key(h: Any) -> str:
    """Headers are matched case- and space-insensitively ("Market Valuein CAD Combined" exists)."""
    return re.sub(r"\s+", " ", str(h or "")).strip().lower()


def is_summary(data: bytes) -> bool:
    if data[:4] != b"PK\x03\x04":
        return False
    try:
        wb = _open(data)
    except ParseError:
        return False
    return {"Balances", "Positions"} <= set(wb.sheetnames)


def _open(data: bytes):
    from openpyxl import load_workbook

    with warnings.catch_warnings():
        warnings.simplefilter("ignore")  # the export has no stylesheet; openpyxl warns about it
        try:
            return load_workbook(io.BytesIO(data), read_only=True, data_only=True)
        except Exception as e:  # noqa: BLE001 - any read failure means "not this format"
            raise ParseError(f"not a Questrade Investment Summary: unreadable XLSX ({type(e).__name__})") from None


def _sheet(wb, name: str, columns: dict[str, str]) -> list[tuple[int, dict[str, Any], dict[str, Any]]]:
    """(spreadsheet row, the row by its own headers for raw, the row by our column names)."""
    rows = [list(r) for r in wb[name].iter_rows(values_only=True)]
    if not rows:
        raise ParseError(f"not a Questrade Investment Summary: sheet {name} is empty")
    header = [_key(h) for h in rows[0]]
    missing = [c for c in columns if c not in header]
    if missing:
        raise ParseError(f"not a Questrade Investment Summary: sheet {name} lacks {', '.join(missing)}")
    out = []
    for i, cells in enumerate(rows[1:], start=2):
        rec = {str(rows[0][j]).strip(): cells[j] for j in range(min(len(cells), len(header))) if rows[0][j]}
        if not any(v not in (None, "") for v in rec.values()):
            continue
        out.append((i, rec, {columns[h]: cells[j] if j < len(cells) else None
                             for j, h in enumerate(header) if h in columns}))
    return out


def as_of(filename: str) -> str:
    m = FILE_DATE.search(filename)
    if not m:
        raise ParseError("no as-of date: the Investment Summary has no date inside, so keep its file name "
                         "(InvestmentSummary_YYYYMMDD.xlsx)")
    try:
        return date(int(m.group(1)), int(m.group(2)), int(m.group(3))).isoformat()
    except ValueError:
        raise ParseError(f"no as-of date: {m.group(0)} in the file name is not a date") from None


def _raw(sheet: str, row: int, rec: dict[str, Any], **extra: str) -> dict[str, Any]:
    return {"sheet": sheet, "row": row, **{k: cell_text(v) for k, v in rec.items()}, **extra}


class QuestradeSummaryParser:
    broker = "questrade"
    name = "questrade-summary"
    version = "1"
    kind = "snapshot"

    def detect(self, data: bytes, filename: str) -> bool:
        return is_summary(data)

    def parse(self, data: bytes, filename: str, ctx: ParseContext) -> list[Row]:
        day = as_of(filename)
        wb = _open(data)
        for s in ("Balances", "Positions"):
            if s not in wb.sheetnames:
                raise ParseError(f"not a Questrade Investment Summary: no sheet named {s}")
        balances = _sheet(wb, "Balances", BALANCES)
        positions = _sheet(wb, "Positions", POSITIONS)
        return _Parse(ctx, day).run(balances, positions)

    def rule_keys(self, raw: dict[str, Any]) -> RuleKeys:
        sym = (raw.get("Equity Symbol") or "").strip().upper()
        return RuleKeys(action=None, symbol=sym or None)


class _Parse:
    def __init__(self, ctx: ParseContext, day: str):
        self.ctx, self.day = ctx, day
        self.accounts = {_digits(a.external_number): a for a in ctx.accounts if a.external_number}

    def _account(self, w: Work, number: Any, label: Any) -> str | None:
        num = cell_text(number)
        acct = self.accounts.get(_digits(num))
        if acct is None:
            lbl = cell_text(label)
            untracked(w, {"number": num, "account_type": lbl or None,
                          "proposed_type": ACCOUNT_TYPES.get(lbl.upper(), "OTHER"),
                          "proposed_management": "self_directed"})
            return None
        if self.ctx.target_account_id is not None and acct.id != self.ctx.target_account_id:
            other_account(w)
            return None
        w.account = str(acct.id)
        return w.account

    def run(self, balances, positions) -> list[Row]:
        works: list[Work] = []
        totals: dict[tuple[str, str], Decimal] = {}
        labels: dict[str, Any] = {}
        for i, rec, b in balances:
            labels[_digits(cell_text(b["account"]))] = b["account_type"]
            for cur in ("CAD", "USD"):
                w = Work(Row(row_no=len(works) + 1, raw=_raw("Balances", i, rec, currency=cur), status="ok"))
                works.append(w)
                acct = self._account(w, b["account"], b["account_type"])
                if acct is None:
                    continue
                try:
                    w.n = cash(acct, self.day, cur, dec(b[f"cash_{cur.lower()}"], f"Cash in {cur}"))
                    total = dec(b[f"total_{cur.lower()}"], f"Total Equity in {cur}", required=False)
                    if total is not None:
                        totals[(acct, cur)] = total
                except LineError as e:
                    w.error(e.code, e.text)
        for i, rec, p in positions:
            w = Work(Row(row_no=len(works) + 1, raw=_raw("Positions", i, rec), status="ok"))
            works.append(w)
            acct = self._account(w, p["account"], labels.get(_digits(cell_text(p["account"]))))
            if acct is None:
                continue
            try:
                w.n = self._position(acct, p)
            except LineError as e:
                w.error(e.code, e.text)
        check_totals(works, totals)
        return finish(works)

    def _position(self, acct: str, p: dict[str, Any]) -> dict[str, Any]:
        sym = cell_text(p["symbol"]).upper()
        currency = cell_text(p["currency"]).upper()
        if currency not in ("CAD", "USD"):
            raise LineError("bad_currency", f"unexpected currency {cell_text(p['currency'])!r}")
        qty = dec(p["quantity"], "Quantity")
        if qty <= 0:
            raise LineError("bad_quantity", f"quantity {qty} is not positive (long positions only)")
        if rule := self.ctx.symbol_rules.get(sym):
            symbol, exchange = rule
        elif not LISTED.match(sym):
            raise LineError("unknown_symbol", f"unrecognised symbol {cell_text(p['symbol'])!r}; choose the security "
                                              "in the preview")
        elif currency == "USD" and "." not in sym:
            symbol, exchange = sym, "US"
        elif currency == "CAD":
            symbol, exchange = sym, "TSX"  # no suffix in this file: a CAD position is a TSX listing (.UN units too)
        else:
            raise LineError("unknown_symbol", f"unrecognised symbol {cell_text(p['symbol'])!r}; choose the security "
                                              "in the preview")
        sec = security(symbol, exchange, cell_text(p["description"]), EXCHANGE_CURRENCY[exchange])
        return position(acct, self.day, sec, qty, currency, dec(p["price"], "Market Price", required=False),
                        dec(p["cost"], "Position Cost", required=False),
                        dec(p["market_value"], "Market Value", required=False), currency,
                        cell_text(p["asset_class"]))
