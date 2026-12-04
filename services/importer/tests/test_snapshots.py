"""Snapshot parsers against hand-checked golden fixtures (specs/import-snapshots.md, D-22, D-44, specs/testing.md)."""

from __future__ import annotations

import uuid
from dataclasses import replace

import pytest

from importer.parsers import default_parsers, snapshot_parsers
from importer.parsers.base import ParseError
from importer.parsers.snapshots.questrade import QuestradeSummaryParser
from importer.parsers.snapshots.wealthsimple import WealthsimpleHoldingsParser

from .golden import TESTDATA, expected, first_difference, load_context

QT = TESTDATA / "snapshots" / "questrade_summary"
WS = TESTDATA / "snapshots" / "wealthsimple_holdings"
QT_FILE = "InvestmentSummary_20251128.xlsx"
WS_FILE = "holdings-report-2025-11-28.csv"

LINE_DEFAULTS = {"security": None, "quantity": None, "cash": None, "broker_price": None, "broker_book_value": None,
                 "broker_market_value": None, "value_currency": None, "asset_class_hint": None}
SEC_DEFAULTS = {"broker_code": None, "security_id": None, "proposed": None, "security_type": None, "gic": None}


def _expand(e: dict):
    if e["status"] == "skipped":
        return {"untracked_account": e["untracked"]} if "untracked" in e else None
    n = e["normalized"]
    if n is None:
        return None
    n = {**LINE_DEFAULTS, **n}
    if n["security"] is not None:
        n["security"] = {**SEC_DEFAULTS, **n["security"]}
    return n


def check(rows, exp: dict) -> None:
    got = {r.row_no: r for r in rows}
    assert sorted(got) == [e["row_no"] for e in exp["rows"]], "staged row numbers differ"
    for e in exp["rows"]:
        r = got[e["row_no"]]
        diff = first_difference(
            {"status": e["status"], "messages": e.get("messages", []), "normalized": _expand(e)},
            {"status": r.status, "messages": [[m["level"], m["code"]] for m in r.messages], "normalized": r.normalized},
        )
        assert diff is None, f"row {e['row_no']}{diff}"


def qt(name=QT_FILE, data=None, **ctx):
    data = data if data is not None else (QT / "input" / QT_FILE).read_bytes()
    return QuestradeSummaryParser().parse(data, name, replace(load_context(QT), **ctx))


def ws(name=WS_FILE, data=None, **ctx):
    data = data if data is not None else (WS / "input" / WS_FILE).read_bytes()
    return WealthsimpleHoldingsParser().parse(data, name, replace(load_context(WS), **ctx))


def test_questrade_summary_matches_golden_output():
    check(qt(), expected(QT, "InvestmentSummary_20251128.json"))


def test_wealthsimple_holdings_match_golden_output():
    check(ws(), expected(WS, "holdings-report-2025-11-28.json"))


def test_raw_keeps_the_source_row():
    rows = qt()
    cad, usd = rows[0], rows[1]
    assert (cad.raw["sheet"], cad.raw["row"], cad.raw["currency"]) == ("Balances", 2, "CAD")
    assert (usd.raw["sheet"], usd.raw["row"], usd.raw["currency"]) == ("Balances", 2, "USD")
    assert cad.raw["Cash in CAD"] == "1234.56"  # the cell as written, not the normalized value
    pos = next(r for r in rows if r.raw.get("sheet") == "Positions")
    assert pos.raw["row"] == 2 and pos.raw["Equity Symbol"] == "QZGR"
    assert ws()[0].raw["Symbol"] == "QZWS"


def test_detect_by_shape():
    qt_bytes, ws_bytes = (QT / "input" / QT_FILE).read_bytes(), (WS / "input" / WS_FILE).read_bytes()
    activities = {
        "questrade": (TESTDATA / "questrade" / "synthetic_activities" / "input" / "activities.xlsx").read_bytes(),
        "wealthsimple": (TESTDATA / "wealthsimple" / "synthetic_activities" / "input" / "activities.csv").read_bytes(),
    }
    snaps = snapshot_parsers()
    assert snaps["questrade"].detect(qt_bytes, QT_FILE) and snaps["wealthsimple"].detect(ws_bytes, WS_FILE)
    assert not snaps["questrade"].detect(activities["questrade"], "a.xlsx")
    assert not snaps["wealthsimple"].detect(activities["wealthsimple"], "a.csv")
    assert not snaps["questrade"].detect(ws_bytes, WS_FILE) and not snaps["wealthsimple"].detect(qt_bytes, QT_FILE)
    assert not snaps["questrade"].detect(b"PK\x03\x04garbage", "x.xlsx")
    assert set(snaps) == set(default_parsers())


def test_questrade_needs_the_file_name_date():
    with pytest.raises(ParseError, match="no as-of date"):
        qt(name="summary.xlsx")
    with pytest.raises(ParseError, match="not a date"):
        qt(name="InvestmentSummary_20251399.xlsx")
    assert {r.normalized["as_of"] for r in qt(name="InvestmentSummary_20240102 (1).xlsx") if r.status == "ok"} == {
        "2024-01-02"}


def test_wealthsimple_without_footer_takes_the_file_name_date():
    data = (WS / "input" / WS_FILE).read_bytes().decode()
    no_footer = data[: data.rindex('"As of')].encode()
    assert {r.normalized["as_of"] for r in ws(data=no_footer) if r.normalized and "as_of" in r.normalized} == {
        "2025-11-28"}
    with pytest.raises(ParseError, match="no as-of date"):
        ws(name="holdings.csv", data=no_footer)


def test_target_account_skips_the_others():
    fhsa = uuid.UUID("20000000-0000-0000-0000-000000000002")
    rows = qt(target_account_id=fhsa)
    kept = {r.row_no for r in rows if r.status != "skipped"}
    assert kept == {5, 6, 12}
    assert next(r for r in rows if r.row_no == 1).messages[0]["code"] == "other_account"


def test_symbol_rule_places_an_unknown_listing():
    rows = ws(symbol_rules={"QZXX": ("QZXX", "CSE")})
    r = next(r for r in rows if r.row_no == 8)
    assert r.status == "ok" and r.normalized["security"]["exchange"] == "CSE"
    assert WealthsimpleHoldingsParser().rule_keys(r.raw).symbol == "QZXX"
    assert WealthsimpleHoldingsParser().rule_keys(next(x for x in rows if x.row_no == 5).raw).symbol is None


def test_bad_cells_are_row_errors():
    data = (WS / "input" / WS_FILE).read_bytes().decode()
    data = data.replace('"ZZWS","NYSE","XNYS","Zedco Synthetic Wealth Inc.","EQUITY","2","LONG"',
                        '"ZZWS","NYSE","XNYS","Zedco Synthetic Wealth Inc.","EQUITY","two","LONG"')
    data = data.replace('"USD","","","US Dollar","CURRENCY","3.21"', '"EUR","","","Euro","CURRENCY","3.21"')
    rows = {r.row_no: r for r in ws(data=data.encode())}
    assert [m["code"] for m in rows[3].messages] == ["bad_number"]
    assert [m["code"] for m in rows[6].messages] == ["bad_currency"]


def test_not_a_snapshot():
    with pytest.raises(ParseError):
        ws(data=b"a,b\n1,2\n")
    with pytest.raises(ParseError):
        qt(data=(TESTDATA / "questrade" / "synthetic_activities" / "input" / "activities.xlsx").read_bytes())
