"""Native evidence must never chmod or unlink a subsequent occupant."""

from __future__ import annotations

import os
from pathlib import Path
import stat
import tempfile
import unittest
from unittest.mock import patch

from scripts.acceptance.native_evidence import filesystem
from scripts.acceptance.native_evidence.contract import EvidenceError
from scripts.acceptance.testing.resources import open_descriptors


class NativePublicationTests(unittest.TestCase):
    def setUp(self) -> None:
        descriptors = open_descriptors()
        self.addCleanup(lambda: self.assertEqual(open_descriptors(), descriptors))
        directory = tempfile.TemporaryDirectory(prefix="native-publication-")
        self.addCleanup(directory.cleanup)
        self.parent = Path(directory.name).resolve()
        self.target = self.parent / "aggregate.json"

    def test_replaced_destination_cannot_redirect_chmod_or_acknowledge_a_symlink(self) -> None:
        sentinel = self.parent / "other"
        sentinel.write_bytes(b"untouched")
        sentinel.chmod(0o640)
        replace = os.replace

        def swap(name: str, final: str | Path, *, src_dir_fd: int | None = None,
                 dst_dir_fd: int | None = None) -> None:
            replace(name, final, src_dir_fd=src_dir_fd, dst_dir_fd=dst_dir_fd)
            self.target.unlink()
            self.target.symlink_to(sentinel)

        failure = None
        with patch.object(os, "replace", side_effect=swap):
            try:
                filesystem._write_atomic(self.target, {"status": "passed"})
            except EvidenceError as error:
                failure = error
        self.assertEqual(stat.S_IMODE(sentinel.stat().st_mode), 0o640)
        self.assertEqual(self.target.readlink(), sentinel)
        self.assertIsNotNone(failure)

    def test_parent_sync_failure_keeps_the_reused_stage_and_typed_failure(self) -> None:
        occupied: list[Path] = []
        failure = OSError("directory sync")
        sync = os.fsync

        def reuse(descriptor: int) -> None:
            if stat.S_ISREG(os.fstat(descriptor).st_mode):
                sync(descriptor)
                occupied.extend(self.parent.glob(".aggregate.json.*.tmp"))
                return
            self.assertEqual(len(occupied), 1)
            self.assertFalse(occupied[0].exists())
            occupied[0].write_bytes(b"new occupant")
            raise failure

        with patch.object(os, "fsync", side_effect=reuse), \
                self.assertRaisesRegex(EvidenceError, "^evidence_directory_sync_failed$") as caught:
            filesystem._write_bytes_atomic(self.target, b"initial")
        self.assertIs(caught.exception.__cause__, failure)
        self.assertEqual(self.target.read_bytes(), b"initial")
        self.assertTrue(occupied[0].exists(), "a later staging entry was removed")
        actual = filesystem._write_atomic(self.target, {"verdict": "pass", "count": 1})
        self.assertEqual(actual, b'{"count":1,"verdict":"pass"}\n')
        self.assertEqual(self.target.read_bytes(), actual)
        self.assertEqual(stat.S_IMODE(self.target.stat().st_mode), 0o600)
        self.assertEqual(occupied[0].read_bytes(), b"new occupant")
