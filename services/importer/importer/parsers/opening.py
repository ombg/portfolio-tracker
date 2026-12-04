"""Opening positions CSV (specs/data-quality.md "Opening positions", D-24, D-31, D-44): positions and cash held before
an account's first exported activity, staged as TRANSFER_IN rows that commit with origin `opening_balance`.

    account_number,date,kind,symbol,exchange,quantity,price,amount,currency,note

`kind = position`: quantity at price (cost = quantity x price); an empty price leaves the cost to the market value on
that date, labelled estimated (D-31). `kind = cash`: amount. The file is the same for every broker; the broker
chosen at upload says which accounts it may name. Recognised by its header (`detect`)."""

from __future__ import annotations

import csv
import hashlib
import io
import re
from datetime import date
from decimal import Decimal, InvalidOperation
from typing import Any

from .base import EXCHANGE_CURRENCY, ParseContext, ParseError, Row, RuleKeys
from .common import fmt

HEADER = ("account_number", "date", "kind", "symbol", "exchange", "quantity", "price", "amount", "currency", "note")
LISTED = re.compile(r"^[A-Z][A-Z0-9]*(\.[A-Z0-9]+)*$")


def _norm_number(s: str) -> str:
    return re.sub(r"[\s-]", "", s).upper()


def _decode(data: bytes) -> str | None:
    if data[:4] == b"PK\x03\x04":
        return None
    try:
        return data.decode("utf-8-sig")
    except UnicodeDecodeError:
        return None


def is_opening(data: bytes) -> bool:
    text = _decode(data)
    if text is None:
        return False
    first = next(csv.reader(io.StringIO(text)), [])
    return [h.strip().lower() for h in first[:3]] == list(HEADER[:3])


class _LineError(Exception):
    def __init__(self, code: str, text: str):
        super().__init__(text)
        self.code, self.text = code, text


def _dec(s: str, column: str) -> Decimal | None:
    s = s.strip().replace(",", "")
    if not s:
        return None
    try:
        d = Decimal(s)
    except InvalidOperation:
        raise _LineError("bad_number", f"{column} is not a number: {s!r}") from None
    if not d.is_finite():
        raise _LineError("bad_number", f"{column} is not a number: {s!r}")
    return d


def natural_key(account_id: str, rec: dict[str, str]) -> str:
    parts = ["opening", account_id, rec["date"], rec["kind"].lower(), rec["symbol"].upper(), rec["exchange"].upper(),
             fmt(_dec(rec["quantity"], "quantity")) or "", fmt(_dec(rec["price"], "price")) or "",
             fmt(_dec(rec["amount"], "amount")) or "", rec["currency"].upper()]
    return hashlib.sha256("|".join(parts).encode()).hexdigest()


class OpeningPositionsParser:
    kind = "opening"
    version = "1"

    def __init__(self, broker: str):
        self.broker = broker
        self.name = f"{broker}-opening"

    def detect(self, data: bytes, filename: str) -> bool:
        return is_opening(data)

    def parse(self, data: bytes, filename: str, ctx: ParseContext) -> list[Row]:
        text = _decode(data)
        if text is None:
            raise ParseError("not an opening-positions CSV: expected a UTF-8 CSV")
        table = list(csv.reader(io.StringIO(text)))
        header = [h.strip().lower() for h in (table[0] if table else [])]
        missing = [h for h in HEADER if h not in header and h != "note"]
        if missing:
            raise ParseError(f"not an opening-positions CSV: missing columns {', '.join(missing)}")
        accounts = {_norm_number(a.external_number): a for a in ctx.accounts if a.external_number}
        rows = []
        for i, cells in enumerate(table[1:], start=2):
            rec = {h: (cells[j].strip() if j < len(cells) else "") for j, h in enumerate(header) if h}
            if not any(rec.values()):
                continue
            rec.setdefault("note", "")
            row = Row(row_no=i, raw={k: cells[j] if j < len(cells) else "" for j, k in enumerate(table[0])},
                      status="ok")
            rows.append(row)
            acct = accounts.get(_norm_number(rec["account_number"]))
            if acct is None:
                row.status = "skipped"
                row.normalized = {"untracked_account": {
                    "number": rec["account_number"], "account_type": None, "proposed_type": "OTHER",
                    "proposed_management": "self_directed"}}
                row.messages = [{"level": "info", "code": "untracked_account",
                                 "text": "account is not tracked; rows are skipped (D-22)"}]
                continue
            if ctx.target_account_id is not None and acct.id != ctx.target_account_id:
                row.status = "skipped"
                row.messages = [{"level": "info", "code": "other_account",
                                 "text": "not the account chosen for this import"}]
                continue
            row.account_id = str(acct.id)
            try:
                row.normalized, msgs = self._line(str(acct.id), rec, ctx)
                row.messages = msgs
                row.status = "warning" if any(m["level"] == "warning" for m in msgs) else "ok"
            except _LineError as e:
                row.status = "error"
                row.messages = [{"level": "error", "code": e.code, "text": e.text}]
        return rows

    def _line(self, account_id: str, rec: dict[str, str], ctx: ParseContext) -> tuple[dict[str, Any], list]:
        try:
            day = date.fromisoformat(rec["date"]).isoformat()
        except ValueError:
            raise _LineError("bad_date", f"date is not YYYY-MM-DD: {rec['date']!r}") from None
        currency = rec["currency"].upper()
        if currency not in ("CAD", "USD"):
            raise _LineError("bad_currency", f"unexpected currency {rec['currency']!r}")
        n: dict[str, Any] = {
            "account_id": account_id, "type": "TRANSFER_IN", "trade_date": day, "settle_date": None,
            "record_date": None, "pay_date": None, "security": None, "quantity": None, "split_ratio": None,
            "price": None, "commission": "0", "gross_amount": None, "net_amount": "0", "currency": currency,
            "fx_rate": None, "fx_source": None, "group": None, "related_row": None, "link_basis": None,
            "allocations": None, "counterparty_account_id": None, "transfer_status": None, "shares_on": None,
            "natural_key": natural_key(account_id, rec),
        }
        msgs: list[dict[str, str]] = []
        kind = rec["kind"].lower()
        if kind == "cash":
            amount = _dec(rec["amount"], "amount")
            if amount is None or amount <= 0:
                raise _LineError("bad_amount", "a cash line needs an amount above 0")
            n["net_amount"] = fmt(amount)
            return n, msgs
        if kind != "position":
            raise _LineError("bad_kind", f"kind must be position or cash, not {rec['kind']!r}")
        sym, exchange = rec["symbol"].upper(), rec["exchange"].upper()
        if rule := ctx.symbol_rules.get(sym):
            sym, exchange = rule
        if not LISTED.match(sym):
            raise _LineError("unknown_symbol", f"unrecognised symbol {rec['symbol']!r}")
        if exchange not in EXCHANGE_CURRENCY:
            raise _LineError("unknown_symbol", f"exchange must be one of {', '.join(EXCHANGE_CURRENCY)}, not "
                                               f"{rec['exchange']!r}")
        qty = _dec(rec["quantity"], "quantity")
        if qty is None or qty <= 0:
            raise _LineError("bad_quantity", "a position needs a quantity above 0")
        price = _dec(rec["price"], "price")
        if price is not None and price <= 0:
            raise _LineError("bad_price", "price must be above 0, or empty for an estimated cost")
        n["security"] = {"symbol": sym, "exchange": exchange, "broker_code": None, "security_id": None,
                         "proposed": None, "name": None, "security_type": None,
                         "trading_currency": EXCHANGE_CURRENCY[exchange], "gic": None}
        n["quantity"] = fmt(qty)
        if price is None:
            msgs.append({"level": "warning", "code": "estimated_cost",
                         "text": "no price: the cost is the market value on this date, labelled estimated (D-31)"})
        else:
            n["price"], n["gross_amount"] = fmt(price), fmt(qty * price)
        return n, msgs

    def rule_keys(self, raw: dict[str, Any]) -> RuleKeys:
        sym = str(raw.get("symbol") or "").strip().upper()
        return RuleKeys(action=None, symbol=sym or None)
