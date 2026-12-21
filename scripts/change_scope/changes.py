"""Decode raw Git changes without normalizing path bytes."""

from __future__ import annotations

from dataclasses import dataclass
import os
import re


RAW_HEADER = re.compile(
    rb":([0-7]{6}) ([0-7]{6}) (?:[0-9a-f]{40}|[0-9a-f]{64}) "
    rb"(?:[0-9a-f]{40}|[0-9a-f]{64}) ([A-Z])\Z")


class ScopeError(Exception):
    """Selection could not be established; required CI must refuse a safe skip."""


@dataclass(frozen=True)
class Change:
    path: str
    old_mode: str
    new_mode: str
    status: str


def parse_changes(raw: bytes) -> tuple[Change, ...]:
    if not raw:
        return ()
    fields = raw.split(b"\0")
    if fields.pop() != b"" or len(fields) % 2:
        raise ScopeError("Git returned an incomplete change list")
    changes = []
    for index in range(0, len(fields), 2):
        match = RAW_HEADER.fullmatch(fields[index])
        if match is None or not fields[index + 1]:
            raise ScopeError("Git returned a malformed change entry")
        old_mode, new_mode, status = (field.decode("ascii") for field in match.groups())
        changes.append(Change(os.fsdecode(fields[index + 1]), old_mode, new_mode, status))
    return tuple(changes)
