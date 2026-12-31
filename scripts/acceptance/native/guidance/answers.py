"""Read the answers in a published result."""

from __future__ import annotations

import re
from typing import NamedTuple

from scripts.acceptance.evidence.validation import AcceptanceFailure, require

PREAMBLE = b"[delegate responses v1]\n"
SECTION = re.compile(rb"\[delegate response result_index=(\d+) origin=([a-z-]+) bytes=(\d+)\]\n")


class Answer(NamedTuple):
    result_index: int
    origin: str
    body: bytes


def sections(payload: bytes) -> list[Answer]:
    """Return each answer with its origin; a single answer has no sections."""
    if not payload.startswith(PREAMBLE):
        return [Answer(0, "caller", payload)]
    found: list[Answer] = []
    offset = len(PREAMBLE)
    while offset < len(payload):
        header = SECTION.match(payload, offset)
        if header is None:
            raise AcceptanceFailure("the result has a malformed answer section")
        end = header.end() + int(header.group(3))
        require(payload[end:end + 1] == b"\n", "an answer section does not hold its declared bytes")
        found.append(Answer(int(header.group(1)), header.group(2).decode(), payload[header.end():end]))
        offset = end + 1
    return found
