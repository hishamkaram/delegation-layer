"""Complete descriptor writes preserve exact bytes, progress and OS failures."""

from __future__ import annotations

import errno
import os
from pathlib import Path
import sys
import unittest
from unittest.mock import patch

if __package__ in {None, ""}:
    sys.path.insert(0, str(Path(__file__).resolve().parents[4]))

from scripts.acceptance.evidence.byteio import write_all
from scripts.acceptance.testing.resources import open_descriptors
from scripts.release_tests.release_fixture import FixtureTree


DATA = bytes(range(256)) * 4 + b"tail"
REAL_WRITE = os.write


class WriteAllTests(unittest.TestCase):
    def setUp(self) -> None:
        descriptors = open_descriptors()
        self.addCleanup(lambda: self.assertEqual(open_descriptors(), descriptors))
        self.tree = FixtureTree.open(prefix="release-write-all", label="release write-all fixture")
        self.addCleanup(self.tree.dispose)
        self.path = self.tree.root / "target.bin"
        self.descriptor = os.open(self.path, os.O_WRONLY | os.O_CREAT | os.O_EXCL, 0o600)
        self.addCleanup(os.close, self.descriptor)
        self.calls: list[int] = []

    def short_writes(self, size: int, *, then: int | None = None):
        """Write at most ``size`` bytes per call; after the first call, return ``then`` if given."""
        def write(descriptor: int, data: memoryview) -> int:
            self.calls.append(len(data))
            if then is not None and len(self.calls) > 1:
                return then
            return REAL_WRITE(descriptor, data[:size])
        return patch.object(os, "write", side_effect=write)

    def test_partial_writes_continue_until_every_byte_is_written(self) -> None:
        with self.short_writes(100):
            write_all(self.descriptor, DATA)
        self.assertEqual(self.path.read_bytes(), DATA)
        self.assertEqual(self.calls, list(range(len(DATA), 0, -100)))

    def test_empty_data_makes_no_write(self) -> None:
        with self.short_writes(100):
            write_all(self.descriptor, b"")
        self.assertEqual((self.calls, self.path.read_bytes()), ([], b""))

    def test_zero_or_negative_progress_is_a_raw_eio_error(self) -> None:
        for progress in (0, -1):
            with self.subTest(progress=progress), self.short_writes(10, then=progress):
                with self.assertRaises(OSError) as caught:
                    write_all(self.descriptor, DATA)
            self.assertIs(type(caught.exception), OSError)
            self.assertEqual((caught.exception.errno, caught.exception.strerror),
                             (errno.EIO, "write made no progress"))
            self.calls.clear()
        self.assertEqual(self.path.read_bytes(), DATA[:10] * 2)

    def test_an_os_error_from_the_write_propagates_unchanged(self) -> None:
        fault = OSError(errno.ENOSPC, "disk full")
        with patch.object(os, "write", side_effect=fault):
            with self.assertRaises(OSError) as caught:
                write_all(self.descriptor, DATA)
        self.assertIs(caught.exception, fault)
        self.assertEqual(self.path.read_bytes(), b"")


if __name__ == "__main__":
    unittest.main()
