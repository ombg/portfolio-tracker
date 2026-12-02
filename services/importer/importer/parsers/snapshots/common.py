"""Shared parts of the snapshot parsers (specs/import-snapshots.md, D-11, D-22, D-44): the staged line, the parse
check against the broker's totals, and the reading of XLSX and CSV cells as decimals."""

from __future__ import annotations

from collections import defaultdict
from dataclasses import dataclass, field
from decimal import Decimal, InvalidOperation
from typing import Any

from ..base import Row
from ..common import fmt

# Per account and currency: cash + positions' market value vs the broker's total (D-44).
TOTAL_TOLERANCE = Decimal("0.05")


class LineError(Exception):
    def __init__(self, code: str, text: str):
        super().__init__(text)
        self.code, self.text = code, text


def dec(v: Any, column: str, required: bool = True) -> Decimal | None:
    """A cell as a decimal. XLSX numbers are binary floats: their shortest repr is the value the broker wrote."""
    if v is None or (isinstance(v, str) and v.strip() == ""):
        if required:
            raise LineError("bad_number", f"{column} is empty")
        return None
    if isinstance(v, bool):
        raise LineError("bad_number", f"{column} is not a number: {v!r}")
    s = repr(v) if isinstance(v, float) else str(v).strip().replace(",", "")
    try:
        d = Decimal(s)
    except InvalidOperation:
        raise LineError("bad_number", f"{column} is not a number: {v!r}") from None
    if not d.is_finite():
        raise LineError("bad_number", f"{column} is not a number: {v!r}")
    return d


def cell_text(v: Any) -> str:
    if v is None:
        return ""
    if isinstance(v, float):
        return repr(v)
    return str(v).strip()


def security(symbol: str, exchange: str, name: str | None, currency: str) -> dict[str, Any]:
    """Same shape as an activity row's security, so the commit places it by the same rules (D-15, D-37)."""
    return {
        "symbol": symbol, "exchange": exchange, "broker_code": None, "security_id": None, "proposed": None,
        "name": name or None, "security_type": None, "trading_currency": currency, "gic": None,
    }


EIGHT = Decimal("1e-8")


def info(d: Decimal | None) -> str | None:
    """A broker figure kept for information, at most 8 places (numeric(24, 8)): the CSV has 20-digit noise."""
    if d is None:
        return None
    return fmt(d.quantize(EIGHT) if d.as_tuple().exponent < -8 else d)


def position(account_id: str, as_of: str, sec: dict[str, Any], quantity: Decimal, currency: str,
             price: Decimal | None, book: Decimal | None, market: Decimal | None, value_currency: str | None,
             hint: str | None) -> dict[str, Any]:
    return {
        "account_id": account_id, "as_of": as_of, "line": "position", "security": sec, "quantity": fmt(quantity),
        "cash": None, "currency": currency, "broker_price": info(price), "broker_book_value": info(book),
        "broker_market_value": info(market), "value_currency": value_currency, "asset_class_hint": hint or None,
    }


def cash(account_id: str, as_of: str, currency: str, amount: Decimal) -> dict[str, Any]:
    return {
        "account_id": account_id, "as_of": as_of, "line": "cash", "security": None, "quantity": None,
        "cash": fmt(amount), "currency": currency, "broker_price": None, "broker_book_value": None,
        "broker_market_value": None, "value_currency": None, "asset_class_hint": None,
    }


@dataclass
class Work:
    row: Row
    account: str | None = None  # the tracked account's id, once known
    n: dict[str, Any] | None = None
    msgs: list[dict[str, str]] = field(default_factory=list)

    def warn(self, code: str, text: str) -> None:
        self.msgs.append({"level": "warning", "code": code, "text": text})

    def error(self, code: str, text: str) -> None:
        self.msgs.append({"level": "error", "code": code, "text": text})


def untracked(w: Work, info: dict[str, Any]) -> None:
    w.row.status = "skipped"
    w.row.normalized = {"untracked_account": info}
    w.msgs.append({"level": "info", "code": "untracked_account",
                   "text": "account is not tracked; its lines are skipped (D-22)"})


def other_account(w: Work) -> None:
    w.row.status = "skipped"
    w.msgs.append({"level": "info", "code": "other_account", "text": "not the account chosen for this import"})


def check_totals(works: list[Work], totals: dict[tuple[str, str], Decimal]) -> None:
    """Warns on every line of an account and currency whose cash + market value is off the broker's total by more
    than the tolerance (D-44). Lines that failed to parse are left out of the sum, so their account is not checked."""
    sums: dict[tuple[str, str], Decimal] = defaultdict(Decimal)
    broken: set[str] = set()
    for w in works:
        if w.row.status == "skipped":
            continue
        if w.n is None:
            if w.account:
                broken.add(w.account)
            continue
        k = (w.n["account_id"], w.n["value_currency"] or w.n["currency"])
        if w.n["line"] == "cash":
            sums[k] += Decimal(w.n["cash"])
        elif w.n["broker_market_value"] is not None:
            sums[k] += Decimal(w.n["broker_market_value"])
        else:
            broken.add(w.n["account_id"])
    for (acct, cur), total in totals.items():
        if acct in broken:
            continue
        got = sums.get((acct, cur), Decimal(0))
        if abs(got - total) > TOTAL_TOLERANCE:
            for w in works:
                if w.n is not None and w.n["account_id"] == acct and (w.n["value_currency"] or w.n["currency"]) == cur:
                    w.warn("total_mismatch", f"cash and market value in {cur} add up to {fmt(got)}, the broker's total "
                                             f"is {fmt(total)}; check the file")


def finish(works: list[Work]) -> list[Row]:
    out = []
    for w in works:
        if w.row.status != "skipped":
            levels = {m["level"] for m in w.msgs}
            w.row.status = "error" if "error" in levels else "warning" if "warning" in levels else "ok"
            w.row.normalized = w.n
        w.row.messages = w.msgs
        w.row.account_id = w.account
        out.append(w.row)
    return out
