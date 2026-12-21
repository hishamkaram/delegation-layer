"""Receipt replacement owns the staged bytes through directory sync."""

from __future__ import annotations

import os
from pathlib import Path
import stat
import tempfile
import unittest
from unittest.mock import patch

from scripts.acceptance.evidence.source import VerificationError
from scripts.acceptance.testing.resources import open_descriptors
from scripts.release_verification import storage


class ReceiptPublicationTests(unittest.TestCase):
    def setUp(self) -> None:
        descriptors = open_descriptors()
        self.addCleanup(lambda: self.assertEqual(open_descriptors(), descriptors))
        directory = tempfile.TemporaryDirectory(prefix="release-receipt-")
        self.addCleanup(directory.cleanup)
        self.parent = Path(directory.name).resolve()
        self.target = self.parent / "result.json"
        self.receipt = {"verdict": "pass", "schema_version": 1}
        self.sync = os.fsync

    def test_sync_failure_preserves_the_new_occupant_and_the_receipt_can_be_replaced(self) -> None:
        stage: list[Path] = []
        failure = OSError("directory sync")

        def reuse(descriptor: int) -> None:
            if stat.S_ISREG(os.fstat(descriptor).st_mode):
                self.sync(descriptor)
                stage.extend(self.parent.glob(".result.json.*.tmp"))
                return
            self.assertEqual(len(stage), 1)
            self.assertFalse(stage[0].exists())
            stage[0].write_bytes(b"other owner")
            raise failure

        with patch.object(os, "fsync", side_effect=reuse), self.assertRaises(VerificationError) as caught:
            storage.write_receipt(self.target, self.receipt)
        self.assertEqual((caught.exception.code, caught.exception.stage),
                         ("receipt_directory_sync_failed", "write-receipt"))
        self.assertIs(caught.exception.__cause__, failure)
        self.assertEqual(self.target.read_bytes(), b'{"schema_version":1,"verdict":"pass"}\n')
        self.assertTrue(stage[0].exists(), "the next owner's staging file was removed")
        retry = {**self.receipt, "verdict": "fail"}
        storage.write_receipt(self.target, retry)
        self.assertEqual(storage.read_receipt(self.target)[0], retry)
        self.assertEqual(stage[0].read_bytes(), b"other owner")

    def test_a_replaced_stage_cannot_overwrite_the_prior_receipt(self) -> None:
        self.target.write_bytes(b"previous")

        def swap(descriptor: int) -> None:
            self.sync(descriptor)
            if stat.S_ISREG(os.fstat(descriptor).st_mode):
                stage, = self.parent.glob(".result.json.*.tmp")
                stage.unlink()
                stage.write_bytes(b"unrelated")

        error = None
        with patch.object(os, "fsync", side_effect=swap):
            try:
                storage.write_receipt(self.target, self.receipt)
            except VerificationError as failure:
                error = failure
        self.assertEqual(self.target.read_bytes(), b"previous")
        stage, = self.parent.glob(".result.json.*.tmp")
        self.assertEqual(stage.read_bytes(), b"unrelated")
        self.assertIsNotNone(error)
        assert error is not None
        self.assertEqual(error.code, "unsafe_receipt_path")

    def test_directory_close_failure_has_one_attempt_and_keeps_the_sync_error_contract(self) -> None:
        failure = OSError("directory close")
        close = os.close
        attempts: list[int] = []

        def close_once(descriptor: int) -> None:
            held = os.fstat(descriptor)
            close(descriptor)
            if stat.S_ISDIR(held.st_mode):
                attempts.append(descriptor)
                raise failure

        with patch.object(os, "close", side_effect=close_once), self.assertRaises(VerificationError) as caught:
            storage.write_receipt(self.target, self.receipt)
        self.assertEqual(len(attempts), 1)
        self.assertEqual(caught.exception.code, "receipt_directory_sync_failed")
        self.assertIs(caught.exception.__cause__, failure)
        self.assertEqual(storage.read_receipt(self.target)[0], self.receipt)
