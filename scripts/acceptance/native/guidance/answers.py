"""Read the answers in a published result."""

from __future__ import annotations

import re

from scripts.acceptance.evidence.validation import AcceptanceFailure, require

PREAMBLE = b"[delegate responses v1]\n"
SECTION = re.compile(rb"\[delegate response result_index=(\d+) origin=([a-z-]+) bytes=(\d+)\]\n")


def sections(payload: bytes) -> list[tuple[str, bytes]]:
    """Return each answer with its origin; a single answer has no sections."""
    if not payload.startswith(PREAMBLE):
        return [("caller", payload)]
    found: list[tuple[str, bytes]] = []
    offset = len(PREAMBLE)
    while offset < len(payload):
        header = SECTION.match(payload, offset)
        if header is None:
            raise AcceptanceFailure("the result has a malformed answer section")
        end = header.end() + int(header.group(3))
        require(payload[end:end + 1] == b"\n", "an answer section does not hold its declared bytes")
        found.append((header.group(2).decode(), payload[header.end():end]))
        offset = end + 1
    return found
