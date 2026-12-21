"""Quarantine faults retain the input and settle only the pins actually opened."""

import errno
import os
from pathlib import Path
import tempfile
import unittest
from unittest.mock import patch

from scripts.acceptance.directories.operations import clear_owned_directory
from scripts.acceptance.testing.resources import DirectoryPinOwner


class QuarantineTests(unittest.TestCase):
    def test_quarantine_stat_failure_closes_the_new_pin(self):
        root = Path(self.enterContext(tempfile.TemporaryDirectory())).resolve()
        token = DirectoryPinOwner(self).create("fixture", root / "tree", root)
        marker = token.directory / "marker"
        marker.write_bytes(b"retain")
        native_stat = os.fstat
        pins = {token.directory_fd, token.parent_fd}
        failed = []
        fault = OSError("quarantine identity unavailable")

        def refuse(fd):
            if fd not in pins:
                failed.append(fd)
                raise fault
            return native_stat(fd)

        with patch.object(os, "fstat", side_effect=refuse), self.assertRaises(OSError) as error:
            clear_owned_directory(token)
        self.assertIs(error.exception, fault)
        self.assertEqual(len(failed), 1)
        try:
            native_stat(failed[0])
        except OSError as closed:
            self.assertEqual(closed.errno, errno.EBADF)
        else:
            os.close(failed[0])
            self.fail("unidentified quarantine descriptor was leaked")
        self.assertEqual(marker.read_bytes(), b"retain")

    def test_failed_move_preserves_a_second_cleanup_refusal(self):
        root = Path(self.enterContext(tempfile.TemporaryDirectory())).resolve()
        token = DirectoryPinOwner(self).create("fixture", root / "tree", root)
        marker = token.directory / "marker"
        marker.write_bytes(b"retain")
        fault = OSError("move refused")
        with patch.object(os, "rename", side_effect=fault), \
                patch.object(os, "rmdir", side_effect=OSError("quarantine retained")), \
                self.assertRaises(OSError) as error:
            clear_owned_directory(token)
        self.assertIs(error.exception, fault)
        self.assertIn("quarantine retained", str(getattr(fault, "__notes__", [])))
        self.assertEqual(marker.read_bytes(), b"retain")
        self.assertEqual(len(list(token.directory.glob(".delegate-cleanup-*"))), 1)
