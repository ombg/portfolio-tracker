"""Private smoke test (make smoke-private, specs/testing.md, D-20).

Runs the broker parsers over the real exports in a read-only `data/` folder and prints counts only: rows per account
and status, the importer's own message codes, and how many rows the duplicate rule (D-8) would drop across files.
Account numbers, names, file names, dates, symbols and amounts are never printed; files and accounts are numbered.
Nothing is written anywhere: no database, no file store, no network (the script runs the container with
--network none and a read-only file system).

Layout: `<root>/accounts.md` (a Markdown table with the columns `Account Number`, `Type` and `Broker`), one folder
per broker (`questrade/`, `wealthsimple/`) holding its exports and holdings files, and optionally
`<root>/opening-positions.csv` (D-24). Holdings files and the opening positions are recognised by shape, like at
upload (D-44); other files a parser refuses are counted as "not an activities export".

Reconciliation (#46): the activity rows of every file (duplicates across files dropped, D-8) and the opening positions
are replayed per account up to the account's newest holdings file: quantity per symbol (buys, transfers in and DRIP
add, sales and transfers out take away, splits, symbol changes and journals move shares as signed) and cash per
currency as the sum of net amounts (calculations.md, Cash). They are compared with the file within 0.0001 units and
0.01 of the currency (D-11), and only the number of lines that match and differ is printed, by kind of difference.
"""

from __future__ import annotations

import sys
import traceback
import uuid
from collections import Counter
from dataclasses import dataclass, field
from pathlib import Path

from decimal import Decimal

from .parsers import default_parsers, detected_parsers
from .parsers.base import ParseContext, ParseError, Row, TrackedAccount
from .parsers.opening import OpeningPositionsParser

QTY_TOLERANCE, CASH_TOLERANCE = Decimal("0.0001"), Decimal("0.01")
ADDS = {"BUY", "DRIP", "TRANSFER_IN"}
TAKES = {"SELL", "TRANSFER_OUT"}
SIGNED = {"SPLIT", "SYMBOL_CHANGE", "JOURNAL"}

EXTENSIONS = {".csv", ".xlsx"}
UNTRACKED = "untracked accounts"
UNMAPPED = "unmapped rows"
STATUS_ORDER = ("ok", "warning", "error", "skipped")
ACCOUNT_TYPES = ("TFSA", "FHSA", "RRSP", "RESP")
# Synthetic account ids: stable per number within a run, never derived into output.
_NAMESPACE = uuid.UUID("6f1d3c52-8a4e-4c1b-9a57-2f6a1c0e9b11")


@dataclass
class Account:
    label: str  # "account 2 (TFSA)": position in accounts.md for that broker, and its type
    tracked: TrackedAccount


@dataclass
class FileReport:
    label: str
    rows: int = 0
    by_account: dict[str, Counter[str]] = field(default_factory=dict)
    codes: Counter[str] = field(default_factory=Counter)
    duplicates: int = 0  # rows already stored by an earlier file (D-8)
    new: int = 0  # ok/warning rows a commit would add


def read_accounts(path: Path) -> dict[str, list[Account]]:
    """accounts.md -> accounts per broker code, in the file's order."""
    out: dict[str, list[Account]] = {}
    if not path.is_file():
        return out
    header: list[str] | None = None
    for line in path.read_text(encoding="utf-8").splitlines():
        line = line.strip()
        if not line.startswith("|"):
            header = None if not line else header
            continue
        cells = [c.strip() for c in line.strip("|").split("|")]
        if header is None:
            header = [c.lower() for c in cells]
            continue
        if all(set(c) <= set("-: ") for c in cells):
            continue
        rec = dict(zip(header, cells))
        number, broker = rec.get("account number", ""), rec.get("broker", "").lower()
        if not number or not broker:
            continue
        kind = next((t for t in ACCOUNT_TYPES if t in rec.get("type", "").upper()), "OTHER")
        accounts = out.setdefault(broker, [])
        label = f"account {len(accounts) + 1} ({kind})"
        accounts.append(Account(label, TrackedAccount(
            id=uuid.uuid5(_NAMESPACE, f"{broker}|{number}"), external_number=number, name=label, type=kind,
            base_currency="CAD")))
    return out


def run(root: Path, out=sys.stdout) -> int:
    """Prints the report; returns the exit status (1 when a parser crashed or nothing was found)."""
    parsers = default_parsers()
    detected = detected_parsers()
    accounts = read_accounts(root / "accounts.md")
    say = lambda s="": print(s, file=out)  # noqa: E731
    crashed = 0
    activity_files = 0
    if not accounts:
        say("accounts.md: missing or without accounts; every row counts as an untracked account")

    for broker, parser in parsers.items():
        folder = root / broker
        files = sorted(p for p in folder.glob("*") if p.is_file() and p.suffix.lower() in EXTENSIONS) \
            if folder.is_dir() else []
        tracked = accounts.get(broker, [])
        labels = {str(a.tracked.id): a.label for a in tracked}
        ctx = ParseContext(broker=broker, accounts=tuple(a.tracked for a in tracked), target_account_id=None)
        say(f"{broker}: {len(tracked)} tracked accounts, {len(files)} files")

        stored: Counter[str] = Counter()  # natural key -> rows the ledger would hold after the files so far
        ledger: dict[str, list[dict]] = {}  # natural key -> the normalized rows kept for it
        snapshots: list[Row] = []
        left_out: Counter[str] = Counter()  # error rows per account label (UNMAPPED: no account), not replayed
        refused = 0
        opening = root / "opening-positions.csv"
        if opening.is_file():
            try:
                kept = [r for r in OpeningPositionsParser(broker).parse(opening.read_bytes(), opening.name, ctx)
                        if r.status in ("ok", "warning")]
                for r in kept:
                    ledger.setdefault(r.normalized["natural_key"], []).append(r.normalized)
                say(f"  opening positions: {len(kept)} rows for this broker's accounts")
            except Exception as e:  # noqa: BLE001 - reported like a parser crash, without the message
                crashed += 1
                say(f"  opening positions: parser crashed ({type(e).__name__})")
        for i, path in enumerate(files, 1):
            label = f"file {i} of {len(files)}"
            data = path.read_bytes()
            snap = next((p for p in detected.get(broker, []) if p.kind == "snapshot" and p.detect(data, path.name)),
                        None)
            if snap is not None:
                try:
                    rows = snap.parse(data, path.name, ctx)
                except Exception as e:  # noqa: BLE001
                    crashed += 1
                    say(f"  {label}: holdings file, parser crashed ({type(e).__name__})")
                    continue
                c = Counter(r.status for r in rows)
                say(f"  {label}: holdings file, {len(rows)} lines: " + ", ".join(f"{s} {c[s]}" for s in STATUS_ORDER if c[s]))
                snapshots.extend(r for r in rows if r.status in ("ok", "warning"))
                continue
            try:
                rows = parser.parse(data, path.name, ctx)
            except ParseError:
                refused += 1
                say(f"  {label}: not an activities export (skipped)")
                continue
            except Exception as e:  # a bug: report where, never the message (it may quote the file)
                crashed += 1
                frame = traceback.extract_tb(e.__traceback__)[-1]
                say(f"  {label}: parser crashed ({type(e).__name__} at {Path(frame.filename).name}:{frame.lineno})")
                continue
            activity_files += 1
            before = Counter(stored)
            report = summarize(label, rows, labels, stored)
            print_report(report, say)
            for acct, c in report.by_account.items():
                left_out[acct] += c["error"]
            per_key: Counter[str] = Counter()
            for r in rows:
                n = r.normalized or {}
                if r.status in ("ok", "warning") and n.get("natural_key"):
                    per_key[n["natural_key"]] += 1
                    if per_key[n["natural_key"]] > before[n["natural_key"]]:
                        ledger.setdefault(n["natural_key"], []).append(n)
        reconcile([n for rows in ledger.values() for n in rows], snapshots, labels, say, left_out)
        totals = sum(stored.values())
        say(f"  {broker} total: a commit of every file in this order would hold {totals} ledger rows"
            + (f"; {refused} {'file was' if refused == 1 else 'files were'} not an activities export" if refused else ""))
        say()

    if activity_files == 0:
        say("no activities export found")
        return 1
    say("result: " + ("FAIL, a parser crashed" if crashed else "parsers ran on every file"))
    return 1 if crashed else 0


def summarize(label: str, rows: list[Row], labels: dict[str, str], stored: Counter[str]) -> FileReport:
    report = FileReport(label, rows=len(rows))
    in_file: Counter[str] = Counter()
    for r in rows:
        n = r.normalized or {}
        if r.status == "skipped":
            acct = UNTRACKED
        elif r.normalized is None:
            acct = UNMAPPED  # the parser could not map the row at all, so it names no account
        else:
            acct = labels.get(str(n.get("account_id")), UNTRACKED)
        report.by_account.setdefault(acct, Counter())[r.status] += 1
        for m in r.messages:
            if m.get("level") in ("warning", "error"):
                report.codes[f'{m["level"]} {m["code"]}'] += 1
        if r.status in ("ok", "warning") and n.get("natural_key"):
            in_file[n["natural_key"]] += 1
    # D-8: of k rows with one key, the first m are the m rows already stored.
    for key, k in in_file.items():
        dup = min(k, stored[key])
        report.duplicates += dup
        report.new += k - dup
        stored[key] = max(stored[key], k)
    return report


def _symbol(sec: dict | None) -> str | None:
    if not sec:
        return None
    if sec.get("symbol"):
        return str(sec["symbol"]).upper()
    if sec.get("proposed"):
        return str(sec["proposed"]["symbol"]).upper()
    return sec.get("broker_code")


def replay(rows: list[dict], account: str, as_of: str) -> tuple[dict[str, Decimal], dict[str, Decimal], int]:
    """Quantity per symbol and cash per currency of one account up to as_of (inclusive), and the rows whose security
    the smoke test cannot name (an unresolved broker code)."""
    qty: dict[str, Decimal] = Counter()
    cash: dict[str, Decimal] = Counter()
    unnamed = 0
    for n in sorted((n for n in rows if n.get("account_id") == account and n.get("trade_date", "") <= as_of),
                    key=lambda n: n["trade_date"]):
        cash[n["currency"]] += Decimal(n.get("net_amount") or "0")
        sym = _symbol(n.get("security"))
        t = n.get("type")
        if n.get("security") and sym is None:
            unnamed += 1
            continue
        if sym is None:
            continue
        q = Decimal(n["quantity"]) if n.get("quantity") else None
        if t in ADDS and q is not None:
            qty[sym] += abs(q)
        elif t in TAKES and q is not None:
            qty[sym] -= abs(q)
        elif t == "SPLIT" and n.get("split_ratio"):
            qty[sym] *= Decimal(n["split_ratio"])
        elif t in SIGNED and q is not None:
            qty[sym] += q
    return qty, cash, unnamed


def reconcile(rows: list[dict], snapshots: list[Row], labels: dict[str, str], say,
              left_out: Counter[str] | None = None) -> None:
    """Each account's newest holdings file against the replay (#46); counts only. Error rows are not replayed (a
    commit needs them fixed first), so a difference next to them may only mean "fix the preview"."""
    left_out = left_out or Counter()
    newest: dict[str, str] = {}
    for r in snapshots:
        a = r.normalized["account_id"]
        newest[a] = max(newest.get(a, ""), r.normalized["as_of"])
    if not newest:
        say("  reconciliation: no holdings file for a tracked account")
        return
    passed = 0
    for account in sorted(newest, key=lambda a: labels.get(a, a)):
        as_of = newest[account]
        lines = [r.normalized for r in snapshots if r.normalized["account_id"] == account
                 and r.normalized["as_of"] == as_of]
        snap_qty: dict[str, Decimal] = Counter()
        snap_cash: dict[str, Decimal] = Counter()
        for n in lines:
            if n["line"] == "cash":
                snap_cash[n["currency"]] += Decimal(n["cash"])
            else:
                snap_qty[_symbol(n["security"])] += Decimal(n["quantity"])
        qty, cash, unnamed = replay(rows, account, as_of)
        kinds: Counter[str] = Counter()
        pos_ok = pos_n = cash_ok = cash_n = 0
        for sym in set(snap_qty) | {s for s, q in qty.items() if q != 0}:
            pos_n += 1
            d = qty.get(sym, Decimal(0)) - snap_qty.get(sym, Decimal(0))
            if abs(d) <= QTY_TOLERANCE:
                pos_ok += 1
            elif sym not in snap_qty:
                kinds["missing in the holdings file"] += 1
            elif qty.get(sym, Decimal(0)) == 0:
                kinds["missing in the ledger"] += 1
            else:
                kinds["quantity differs"] += 1
        for cur in set(snap_cash) | {c for c, v in cash.items() if v != 0}:
            cash_n += 1
            if abs(cash.get(cur, Decimal(0)) - snap_cash.get(cur, Decimal(0))) <= CASH_TOLERANCE:
                cash_ok += 1
            else:
                kinds["cash differs"] += 1
        ok = not kinds
        passed += ok
        detail = "; ".join(f"{k} {v}" for k, v in sorted(kinds.items()))
        say(f"  reconciliation, {labels.get(account, UNTRACKED)}: positions {pos_ok} of {pos_n} match, cash {cash_ok} "
            f"of {cash_n} match: {'PASS' if ok else 'FAIL, ' + detail}"
            + (f" ({unnamed} rows with a security the smoke test cannot name)" if unnamed else "")
            + (f"; {left_out[labels.get(account, '')]} error rows left out" if left_out[labels.get(account, "")] else ""))
    say(f"  reconciliation: {passed} of {len(newest)} accounts match their newest holdings file"
        + (f"; {left_out[UNMAPPED]} unmapped rows (no account) left out" if left_out[UNMAPPED] else ""))


def print_report(r: FileReport, say) -> None:
    say(f"  {r.label}: {r.rows} rows; {r.new} would be added, {r.duplicates} duplicates of earlier files")
    for acct in sorted(r.by_account, key=lambda a: (a in (UNMAPPED, UNTRACKED), a)):
        c = r.by_account[acct]
        parts = [f"{s} {c[s]}" for s in STATUS_ORDER if c[s]]
        say(f"    {acct}: " + ", ".join(parts))
    for code, k in sorted(r.codes.items()):
        say(f"    {code}: {k}")


if __name__ == "__main__":
    sys.exit(run(Path(sys.argv[1] if len(sys.argv) > 1 else "/private")))
