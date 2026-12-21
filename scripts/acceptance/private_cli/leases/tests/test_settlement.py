"""A closing error must not discard another failure or leave a live lease."""

from contextlib import contextmanager
import errno
import os
from pathlib import Path
import tempfile
import time
import unittest
from unittest.mock import patch

from scripts.acceptance.private_cli.leases.disposal import DisposalLeases
from scripts.acceptance.private_cli.leases.fifo import LiveFIFOLease, LiveFIFOLeaseCohort


@contextmanager
def failing_closes():
    """Return EIO after a real close. Reuse of a spent number must never be attempted."""
    attempted = []
    original = os.close

    def fail(descriptor):
        attempted.append(descriptor)
        original(descriptor)
        raise OSError(errno.EIO, f"pin-{descriptor}.")

    with patch.object(os, "close", fail):
        yield attempted


class SettlementTests(unittest.TestCase):
    def setUp(self):
        self.root = Path(self.enterContext(tempfile.TemporaryDirectory()))
        self.nonce = "d" * 32

    def fifo(self, name):
        path = self.root / name
        os.mkfifo(path, 0o600)
        descriptor = os.open(path, os.O_RDWR | os.O_NONBLOCK)
        self.addCleanup(os.close, descriptor)
        handshake = f"{self.nonce}\t{os.getpid()}\n".encode()
        self.assertEqual(os.write(descriptor, handshake), len(handshake))
        return {"path": path, "task_id": name, "pid": os.getpid()}

    def state(self, name):
        state = self.root / name
        supervisor = state / ".supervisor"
        supervisor.mkdir(mode=0o700, parents=True)
        for lock in ("transition.lock", "bootstrap.lock"):
            (supervisor / lock).touch(mode=0o600)
        return state

    def assert_settled(self, attempted, count, error):
        self.assertEqual(len(attempted), count)
        self.assertEqual(len(set(attempted)), count)
        diagnostics = "\n".join([str(error), *getattr(error, "__notes__", ())])
        for descriptor in attempted:
            self.assertIn(f"pin-{descriptor}.", diagnostics)
            with self.assertRaises(OSError) as fault:
                os.fstat(descriptor)
            self.assertEqual(fault.exception.errno, errno.EBADF)

    def test_bad_handshake_retains_failure_and_both_close_diagnostics(self):
        item = self.fifo("stale")
        with failing_closes() as attempted, self.assertRaisesRegex(RuntimeError, "handshake is invalid") as fault:
            LiveFIFOLease.acquire(item["task_id"], item["pid"], item["path"], "wrong")
        self.assert_settled(attempted, 2, fault.exception)

    def test_cohort_exit_preserves_primary_and_settles_shared_parent_once(self):
        cohort = LiveFIFOLeaseCohort.acquire([self.fifo("one"), self.fifo("two")], self.nonce)
        self.addCleanup(cohort.close)
        primary = RuntimeError("consumer failed")
        with failing_closes() as attempted, self.assertRaises(RuntimeError) as fault:
            with cohort:
                raise primary
        self.assertIs(fault.exception, primary)
        self.assert_settled(attempted, 3, primary)
        cohort.close()

    def test_missing_lock_retains_acquisition_failure_and_all_pin_errors(self):
        state = self.state("missing")
        (state / ".supervisor" / "bootstrap.lock").unlink()
        with DisposalLeases() as leases:
            with failing_closes() as attempted, self.assertRaisesRegex(RuntimeError, "lock is missing") as fault:
                leases.hold(state, time.monotonic())
            self.assertFalse(leases.holds(state))
            self.assert_settled(attempted, 3, fault.exception)

    def test_release_attempts_both_roots_once_and_reports_each_error(self):
        states = [self.state("one"), self.state("two")]
        with DisposalLeases() as leases:
            for state in states:
                leases.hold(state, time.monotonic())
            with failing_closes() as attempted, self.assertRaises(OSError) as fault:
                leases.release_all()
            self.assert_settled(attempted, 10, fault.exception)
            for state in states:
                leases.hold(state, time.monotonic())
                leases.require_held(state)
