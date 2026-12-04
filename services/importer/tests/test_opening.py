"""Opening positions CSV against its hand-written golden fixture (specs/data-quality.md, D-24, D-31, D-44)."""

from __future__ import annotations

import hashlib
import uuid
from dataclasses import replace

import pytest

from importer.parsers import detected_parsers
from importer.parsers.base import ParseError
from importer.parsers.opening import OpeningPositionsParser

from .golden import TESTDATA, check, expected, load_context, natural_keys

FX = TESTDATA / "opening_positions"
NAME = "opening-positions.csv"


def parse(data=None, **ctx):
    data = data if data is not None else (FX / "input" / NAME).read_bytes()
    return OpeningPositionsParser("questrade").parse(data, NAME, replace(load_context(FX), **ctx))


def test_matches_golden_output():
    check(parse(), expected(FX, "opening-positions.json"))


def test_natural_key_formula():
    keys = natural_keys(parse())
    want = hashlib.sha256(
        "opening|20000000-0000-0000-0000-000000000001|2021-01-15|position|QZOP|TSX|100|20||CAD".encode()
    ).hexdigest()
    assert keys[2] == want
    assert len(set(keys.values())) == len(keys)


def test_detected_for_every_broker_and_not_confused_with_other_files():
    data = (FX / "input" / NAME).read_bytes()
    for broker, parsers in detected_parsers().items():
        found = [p for p in parsers if p.detect(data, NAME)]
        assert [p.name for p in found] == [f"{broker}-opening"]
    ws = (TESTDATA / "wealthsimple" / "synthetic_activities" / "input" / "activities.csv").read_bytes()
    assert not OpeningPositionsParser("wealthsimple").detect(ws, "a.csv")


def test_target_account_and_symbol_rule():
    rows = parse(target_account_id=uuid.uuid4())
    assert {r.status for r in rows} == {"skipped"}
    rows = {r.row_no: r for r in parse(symbol_rules={"QZOP": ("QZOQ", "TSX")})}
    assert rows[2].normalized["security"]["symbol"] == "QZOQ"


def test_not_an_opening_file():
    with pytest.raises(ParseError):
        parse(data=b"account_number,date,kind\n")
