"""Registered parsers by broker code: activity exports, and holdings files (snapshots, D-44) recognised by shape."""

from __future__ import annotations

from .base import Parser
from .opening import OpeningPositionsParser
from .questrade import QuestradeParser
from .snapshots.questrade import QuestradeSummaryParser
from .snapshots.wealthsimple import WealthsimpleHoldingsParser
from .wealthsimple import WealthsimpleParser


def default_parsers() -> dict[str, Parser]:
    return {"questrade": QuestradeParser(), "wealthsimple": WealthsimpleParser()}


def snapshot_parsers() -> dict[str, Parser]:
    return {"questrade": QuestradeSummaryParser(), "wealthsimple": WealthsimpleHoldingsParser()}


def detected_parsers() -> dict[str, list[Parser]]:
    """Files other than activity exports, recognised by shape at upload: holdings files and opening positions."""
    snaps = snapshot_parsers()
    return {b: [snaps[b], OpeningPositionsParser(b)] for b in default_parsers()}
