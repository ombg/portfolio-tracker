"""Registered parsers by broker code: activity exports, and holdings files (snapshots, D-44) recognised by shape."""

from __future__ import annotations

from .base import Parser
from .questrade import QuestradeParser
from .snapshots.questrade import QuestradeSummaryParser
from .snapshots.wealthsimple import WealthsimpleHoldingsParser
from .wealthsimple import WealthsimpleParser


def default_parsers() -> dict[str, Parser]:
    return {"questrade": QuestradeParser(), "wealthsimple": WealthsimpleParser()}


def snapshot_parsers() -> dict[str, Parser]:
    return {"questrade": QuestradeSummaryParser(), "wealthsimple": WealthsimpleHoldingsParser()}
