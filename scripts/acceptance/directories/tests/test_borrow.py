"""Borrowing pins a live nested capture directory without transferring ownership."""

import os
from pathlib import Path
import tempfile
from types import SimpleNamespace
import unittest
from unittest.mock import Mock, call, patch

from scripts.acceptance.directories import borrow
from scripts.acceptance.directories.borrow import borrow_capture_root
from scripts.acceptance.directories.operations import rollback_owned_directories
from scripts.acceptance.testing.resources import DirectoryPinOwner


class CaptureBorrowTests(unittest.TestCase):
    def test_borrower_failure_is_preserved_alongside_a_close_fault(self):
        with tempfile.TemporaryDirectory() as directory:
            path = Path(directory).resolve()
            identity = path.stat()
            native_close = os.close
            primary = RuntimeError("capture failed")
            closed = []

            def close(fd):
                native_close(fd)
                closed.append(fd)
                if len(closed) == 1:
                    raise OSError("close refused")

            with self.assertRaises(RuntimeError) as caught, patch.object(os, "close", side_effect=close), \
                    borrow_capture_root(path, (identity.st_dev, identity.st_ino)) as borrowed:
                pins = (borrowed.directory_fd, borrowed.parent_fd)
                raise primary
            self.assertIs(caught.exception, primary)
            self.assertIn("close refused", str(primary.__notes__))
            self.assertEqual(tuple(closed), pins)

    def test_capture_borrow_fences_replaced_directory_without_taking_deletion(self):
        with tempfile.TemporaryDirectory() as directory:
            owner = DirectoryPinOwner(self)
            token = owner.create("captures", Path(directory) / "captures", Path(directory))
            try:
                with borrow_capture_root(token.directory, token.identity) as borrowed:
                    borrowed.assert_live()
                self.assertTrue(borrowed.consumed)
                token.assert_live()
                with self.assertRaisesRegex(RuntimeError, "identity changed"):
                    with borrow_capture_root(token.directory, (0, 0)):
                        self.fail("changed capture pin accepted")
            finally:
                rollback_owned_directories(owner.transfer())

    def test_rejected_child_close_failure_still_releases_the_parent_pin(self):
        close = Mock(side_effect=[OSError("child close failed"), None])
        files = SimpleNamespace(
            O_RDONLY=os.O_RDONLY, O_DIRECTORY=os.O_DIRECTORY, O_NOFOLLOW=os.O_NOFOLLOW,
            open=Mock(return_value=12), fstat=Mock(return_value=SimpleNamespace(st_dev=1, st_ino=2)),
            close=close,
        )
        with (
            patch.object(borrow, "_open_parent_directory", return_value=(11, (3, 4))),
            patch.object(borrow, "os", files),
            self.assertRaisesRegex(OSError, "child close failed"),
        ):
            with borrow_capture_root(Path("/private/captures"), (5, 6)):
                self.fail("mismatched capture pin accepted")
        self.assertEqual(close.call_args_list, [call(12), call(11)])
