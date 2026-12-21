"""Test scopes own any directory pins left after their assertions."""

import sys
from pathlib import Path

if __package__ in {None, ""}:
    _ENTRY_ROOT = str(Path(__file__).resolve().parents[3])
    sys.path[:] = [_ENTRY_ROOT, *(value for value in sys.path[1:] if value != _ENTRY_ROOT)]


from collections.abc import Iterable
import os
from unittest import TestCase

from scripts.acceptance.directories.operations import DirectoryOwner
from scripts.acceptance.directories.operations import OwnedDirectory


def open_descriptors() -> int:
    """Count this process's descriptors; equal counts before and after prove pins were consumed."""
    return len(os.listdir("/dev/fd"))


def track_directory_pins(test_case: TestCase, entries: Iterable[OwnedDirectory]) -> None:
    for entry in entries:
        if not isinstance(entry, OwnedDirectory):
            raise TypeError("test directory pins require an owned directory token")
        test_case.addCleanup(_consume_remaining_pins, entry)


def _consume_remaining_pins(entry: OwnedDirectory) -> None:
    # Test assertions may consume the token or remove its pathname first.
    # Discard only remaining pins; this never claims filesystem cleanup.
    if not entry.consumed:
        entry.consume()


class DirectoryPinOwner(DirectoryOwner):
    """Keep a test's final pin cleanup attached to canonical token transfers."""

    def __init__(self, test_case: TestCase):
        super().__init__()
        self._test_case = test_case
        test_case.addCleanup(self._track_untransferred_pins)

    def _track_untransferred_pins(self) -> None:
        # Creation can register parents and a provisional child before raising.
        # unittest drains each cleanup separately even when another pin fails.
        track_directory_pins(self._test_case, self._entries)

    def transfer(self) -> tuple[OwnedDirectory, ...]:
        entries = super().transfer()
        track_directory_pins(self._test_case, entries)
        return entries
