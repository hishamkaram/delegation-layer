"""An advisory lock belongs to the scope that acquired it even if setup fails."""

import fcntl
import os
from pathlib import Path
import tempfile
import unittest
from unittest.mock import patch

from scripts.acceptance.directories.exclusive import file_lock


class ExclusiveLockTests(unittest.TestCase):
    def test_parent_close_failure_leaves_no_unreturned_lock(self):
        lock = Path(self.enterContext(tempfile.TemporaryDirectory())).resolve() / "acquire.lock"
        held = []
        lock_fd = []
        native_flock = fcntl.flock
        native_close = os.close
        failure = OSError("lock parent pin fault")

        def observe(fd, flags):
            native_flock(fd, flags)
            lock_fd.append(fd)
            held.append(fd)

        def close(fd):
            native_close(fd)
            if fd in held:
                held.remove(fd)
            else:
                raise failure

        try:
            with patch.object(fcntl, "flock", side_effect=observe), \
                    patch.object(os, "close", side_effect=close), self.assertRaises(OSError) as raised, \
                    file_lock(lock):
                self.fail("a failed parent close must abort acquisition")
            self.assertIs(raised.exception, failure)
            self.assertEqual(len(lock_fd), 1)
            self.assertEqual(held, [])
        finally:
            for fd in held:
                native_close(fd)
        with file_lock(lock):
            self.assertTrue(lock.is_file())
