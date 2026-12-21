"""Stop sweeps without losing pending observations."""

from pathlib import Path
import threading
import time
import unittest
import unittest.mock
from unittest.mock import patch
import sys

repository_root = str(Path(__file__).resolve().parents[5])
if repository_root not in sys.path:
    sys.path.insert(0, repository_root)

from scripts.acceptance.private_cli import supervisor as supervisor
from scripts.acceptance.private_cli.leases.tests.disposal import ROOT_ID
from scripts.acceptance.private_cli.leases.tests.disposal import WITNESS_TIMEOUT_SECONDS


class SweepStopTests(unittest.TestCase):
    def test_a_failure_in_any_worker_stops_queued_observations(self):
        failed = threading.Event()
        third_called = threading.Event()
        calls = []

        def observe(task_id, _deadline):
            calls.append(task_id)
            if task_id == "first":
                # Blocked while the second worker fails; a queued third must never start meanwhile.
                failed.wait(WITNESS_TIMEOUT_SECONDS)
                third_called.wait(0.5)
                return ROOT_ID
            if task_id == "second":
                failed.set()
                raise RuntimeError("second observation failed")
            third_called.set()
            return ROOT_ID

        with patch.object(supervisor, "DEFAULT_DISPATCH_WORKERS", 2), \
                self.assertRaisesRegex(RuntimeError, "second observation failed"):
            supervisor.sweep_disposal_observer(
                ("first", "second", "third"), time.monotonic() + WITNESS_TIMEOUT_SECONDS, observe)
        self.assertEqual(sorted(calls), ["first", "second"])
        self.assertFalse(third_called.is_set())


if __name__ == "__main__":
    unittest.main()
