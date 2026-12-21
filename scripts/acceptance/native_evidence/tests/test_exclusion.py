"""Both aggregation locks must be released even after a failed inner unlock."""

import fcntl
import os
from pathlib import Path
import tempfile
import unittest
from unittest.mock import patch

from scripts.acceptance.native_evidence import aggregate


class AggregateExclusionTests(unittest.TestCase):
    def test_inner_unlock_fault_keeps_primary_and_releases_retention_lock(self):
        root = Path(self.enterContext(tempfile.TemporaryDirectory())).resolve()
        fault = OSError("aggregate failure")
        native_flock, native_close = fcntl.flock, os.close
        acquired, unlocked = [], []
        live = set()

        def flock(fd, flags):
            native_flock(fd, flags)
            if flags == fcntl.LOCK_EX:
                acquired.append(fd)
                live.add(fd)
            elif flags == fcntl.LOCK_UN:
                unlocked.append(fd)
                if len(unlocked) == 1:
                    raise OSError("aggregate unlock refused")

        def close(fd):
            native_close(fd)
            live.discard(fd)

        try:
            with patch.object(fcntl, "flock", side_effect=flock), patch.object(os, "close", side_effect=close), \
                    patch.object(aggregate, "_build_aggregate_locked", side_effect=fault), \
                    self.assertRaises(OSError) as raised:
                aggregate.build_aggregate(root / "aggregate", root / "matrix", root / "receipt")
            self.assertEqual(len(acquired), 2)
            self.assertEqual(unlocked, acquired[::-1])
            self.assertEqual(live, set())
            self.assertIs(raised.exception, fault)
            self.assertIn("aggregate unlock refused", str(fault.__notes__))
        finally:
            for fd in live:
                native_close(fd)
