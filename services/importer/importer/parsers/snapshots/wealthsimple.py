"""Wealthsimple holdings report (CSV) as a broker snapshot (specs/import-snapshots.md, D-11, D-22, D-44).

One row per line: `Security Type` CURRENCY is a cash line (Symbol = currency code, Quantity = amount), anything else
a position. The footer `"As of YYYY-MM-DD HH:MM GMT-07:00"` gives the as-of date (in America/Toronto); without it,
the file name's date. Accounts are matched on number only (the robo account's name differs between files)."""

from __future__ import annotations

import csv
import io
import re
from datetime import datetime, timedelta, timezone
from typing import Any
from zoneinfo import ZoneInfo

from ..base import EXCHANGE_CURRENCY, ParseContext, ParseError, Row, RuleKeys
from ..wealthsimple import ACCOUNT_TYPES, LISTED, _base
from .common import LineError, Work, cash, dec, finish, other_account, position, security, untracked

HEADER = ("Account Name", "Account Type", "Account Classification", "Account Number", "Symbol", "Exchange", "MIC",
          "Name", "Security Type", "Quantity", "Position Direction")
FOOTER = re.compile(r"^As of (\d{4}-\d{2}-\d{2}) (\d{2}):(\d{2}) GMT([+-])(\d{2}):(\d{2})$")
FILE_DATE = re.compile(r"(?<!\d)(\d{4})-(\d{2})-(\d{2})(?!\d)")
TORONTO = ZoneInfo("America/Toronto")
# MIC -> exchange (core.security_symbols); unambiguous where the file gives one.
MICS = {"XTSE": "TSX", "XTSX": "TSXV", "NEOE": "NEO", "XCNQ": "CSE", "XNYS": "US", "XNAS": "US", "BATS": "US",
        "ARCX": "US", "XASE": "US"}
EXCHANGES = {"TSX": "TSX", "TSXV": "TSXV", "NEO": "NEO", "CSE": "CSE", "NYSE": "US", "NASDAQ": "US", "BATS": "US",
             "NYSE ARCA": "US", "NYSEARCA": "US", "AMEX": "US"}


def _decode(data: bytes) -> str | None:
    if data[:4] == b"PK\x03\x04":
        return None
    try:
        return data.decode("utf-8-sig")
    except UnicodeDecodeError:
        return None


def is_holdings(data: bytes) -> bool:
    text = _decode(data)
    if text is None:
        return False
    first = next(csv.reader(io.StringIO(text)), [])
    return [h.strip() for h in first[: len(HEADER)]] == list(HEADER)


def as_of(table: list[list[str]], filename: str) -> str:
    for cells in reversed(table):
        line = ",".join(cells).strip()
        if not line:
            continue
        m = FOOTER.match(line)
        if m:
            day, hh, mm, sign, oh, om = m.groups()
            off = timedelta(hours=int(oh), minutes=int(om)) * (1 if sign == "+" else -1)
            t = datetime.fromisoformat(f"{day}T{hh}:{mm}").replace(tzinfo=timezone(off))
            return t.astimezone(TORONTO).date().isoformat()
        break
    m = FILE_DATE.search(filename)
    if m:
        return f"{m.group(1)}-{m.group(2)}-{m.group(3)}"
    raise ParseError("no as-of date: neither the footer \"As of ...\" nor a date in the file name")


class WealthsimpleHoldingsParser:
    broker = "wealthsimple"
    name = "wealthsimple-holdings"
    version = "1"
    kind = "snapshot"

    def detect(self, data: bytes, filename: str) -> bool:
        return is_holdings(data)

    def parse(self, data: bytes, filename: str, ctx: ParseContext) -> list[Row]:
        text = _decode(data)
        if text is None:
            raise ParseError("not a Wealthsimple holdings report: expected a UTF-8 CSV")
        table = list(csv.reader(io.StringIO(text)))
        if not table or [h.strip() for h in table[0][: len(HEADER)]] != list(HEADER):
            raise ParseError("not a Wealthsimple holdings report: unexpected header")
        day = as_of(table, filename)
        header = [h.strip() for h in table[0]]
        records = []
        for i, cells in enumerate(table[1:], start=2):
            if len(cells) < len(HEADER):
                continue  # blank lines and the footer
            rec = {h: (cells[j].strip() if j < len(cells) else "") for j, h in enumerate(header) if h}
            if not rec["Account Number"]:
                continue  # rows without an account number are skipped (import-snapshots.md)
            records.append((i, rec))
        return _Parse(ctx, day).run(records)

    def rule_keys(self, raw: dict[str, Any]) -> RuleKeys:
        if raw.get("Security Type") == "CURRENCY":
            return RuleKeys(action=None, symbol=None)
        sym = (raw.get("Symbol") or "").strip().upper()
        return RuleKeys(action=None, symbol=sym or None)


class _Parse:
    def __init__(self, ctx: ParseContext, day: str):
        self.ctx, self.day = ctx, day
        self.accounts = {_base(a.external_number): a for a in ctx.accounts if a.external_number}

    def run(self, records: list[tuple[int, dict[str, str]]]) -> list[Row]:
        works = []
        for i, rec in records:
            w = Work(Row(row_no=i, raw=rec, status="ok"))
            works.append(w)
            acct = self.accounts.get(_base(rec["Account Number"]))
            if acct is None:
                kind = rec["Account Type"].upper()
                untracked(w, {
                    "number": rec["Account Number"], "account_type": rec["Account Type"] or None,
                    "proposed_type": kind if kind in ACCOUNT_TYPES else "OTHER",
                    "proposed_management": "robo" if rec["Account Classification"] == "Managed" else "self_directed",
                    "proposed_base_currency": "CAD",
                })
                continue
            if self.ctx.target_account_id is not None and acct.id != self.ctx.target_account_id:
                other_account(w)
                continue
            w.account = str(acct.id)
            try:
                w.n = self._line(w.account, rec)
            except LineError as e:
                w.error(e.code, e.text)
        return finish(works)  # no broker total in this file (D-44)

    def _line(self, acct: str, rec: dict[str, str]) -> dict[str, Any]:
        qty = dec(rec["Quantity"], "Quantity")
        if rec["Security Type"] == "CURRENCY":
            cur = rec["Symbol"].upper()
            if cur not in ("CAD", "USD"):
                raise LineError("bad_currency", f"unexpected cash currency {rec['Symbol']!r}")
            return cash(acct, self.day, cur, qty)
        if rec["Position Direction"] and rec["Position Direction"] != "LONG":
            raise LineError("short_position", "short positions are not supported (long positions only)")
        if qty <= 0:
            raise LineError("bad_quantity", f"quantity {qty} is not positive (long positions only)")
        sym = rec["Symbol"].upper()
        if rule := self.ctx.symbol_rules.get(sym):
            symbol, exchange = rule
        else:
            exchange = MICS.get(rec["MIC"].upper()) or EXCHANGES.get(rec["Exchange"].upper())
            symbol = sym[:-3] if sym.endswith(".TO") else sym
            if not LISTED.match(symbol) or exchange is None:
                raise LineError("unknown_symbol", f"unrecognised listing {rec['Symbol']!r} on {rec['Exchange']!r}; "
                                                  "choose the security in the preview")
        price_cur = rec.get("Market Price Currency", "").upper() or None
        value_cur = rec.get("Market Value Currency", "").upper() or None
        book = dec(rec.get("Book Value (Market)"), "Book Value (Market)", required=False)
        return position(acct, self.day, security(symbol, exchange, rec["Name"], EXCHANGE_CURRENCY[exchange]), qty,
                        price_cur or EXCHANGE_CURRENCY[exchange], dec(rec.get("Market Price"), "Market Price",
                                                                      required=False),
                        book, dec(rec.get("Market Value"), "Market Value", required=False), value_cur,
                        rec["Security Type"] or None)
