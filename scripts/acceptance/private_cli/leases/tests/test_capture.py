"""Check observer capture deadlines and public status identity."""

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

from scripts.acceptance.private_cli.tests.capture.roots import exception_capture_paths
from scripts.acceptance.private_cli.tests.capture.roots import set_up_private_capture_root
from scripts.acceptance.private_cli import capture as capture
from scripts.acceptance.private_cli.leases import observer as disposal_observer
from scripts.acceptance.private_cli.leases.tests.recovery import OTHER_TASK_ID
from scripts.acceptance.private_cli.leases.tests.disposal import ROOT_ID
from scripts.acceptance.private_cli.leases.tests.recovery import TASK_ID


def hold_capture_start_lock(test_case, seconds):
    """Hold the shared capture start lock; a timer releases it so code that ignores a deadline fails, never hangs."""
    capture.CAPTURE_START_LOCK.acquire()
    guard = threading.Lock()
    held = [True]

    def release():
        with guard:
            if held[0]:
                held[0] = False
                capture.CAPTURE_START_LOCK.release()

    timer = threading.Timer(seconds, release)
    timer.start()
    test_case.addCleanup(timer.join)
    test_case.addCleanup(timer.cancel)
    test_case.addCleanup(release)
    return release


class ObserverCaptureDeadlineTests(unittest.TestCase):
    """The observer's absolute deadline reaches the existing private control capture owner unchanged."""

    def setUp(self):
        self.capture_root = set_up_private_capture_root(self)

    def capture_files(self):
        return sorted((path.name.rsplit(".", 1)[1], path.stat().st_size)
                      for path in self.capture_root.directory.iterdir())

    def test_absolute_deadline_bounds_launch_lock_and_never_launches_after_expiry(self):
        cases = (
            (True, 0.2, "while waiting to launch"),
            (False, -1.0, "expired before launch"),
        )
        for contended, offset, message in cases:
            with self.subTest(contended=contended), \
                    patch.object(capture.subprocess, "Popen", side_effect=AssertionError("launched")) as popen:
                release = hold_capture_start_lock(self, 2) if contended else (lambda: None)
                try:
                    started = time.monotonic()
                    with self.assertRaisesRegex(TimeoutError, message):
                        capture.run_captured_command(
                            ["private-control"], {}, None, capture_root=self.capture_root,
                            deadline=started + offset)
                    self.assertLess(time.monotonic() - started, 1)
                finally:
                    release()
                popen.assert_not_called()
            # Both refusals precede capture preparation, so no capture file exists.
            self.assertEqual(self.capture_files(), [])

    def test_deadline_consumed_while_preparing_captures_launches_nothing(self):
        """A fake clock passes the deadline while the second capture file opens; the spawn must still be refused."""
        clock = [0.0]
        open_writer = capture._open_capture_writer

        def slow_open(capture_root, name):
            writer = open_writer(capture_root, name)
            if name.endswith(".stderr"):
                clock[0] = 1.2
            return writer

        with patch.object(capture.time, "monotonic", side_effect=lambda: clock[0]), \
                patch.object(capture, "_open_capture_writer", side_effect=slow_open), \
                patch.object(capture.subprocess, "Popen", side_effect=AssertionError("launched")) as popen:
            with self.assertRaisesRegex(TimeoutError, "expired during capture preparation") as raised:
                capture.run_captured_command(["private-control"], {}, None, capture_root=self.capture_root,
                                             deadline=1.0)
        popen.assert_not_called()
        self.assertEqual(self.capture_files(), [("stderr", 0), ("stdout", 0)])
        self.assertEqual(sorted(exception_capture_paths(raised.exception, "retained_capture_paths")),
                         sorted(str(path) for path in self.capture_root.directory.iterdir()))

    def launch_and_record_wait(self, *budget, **deadline):
        """Launch through the real capture owner with a slow fake spawn; return the wait budget it used."""
        process = unittest.mock.Mock(args=["private-control"], returncode=0)
        waits = []

        def slow_spawn(*_args, **_kwargs):
            time.sleep(0.3)
            return process

        with patch.object(capture.subprocess, "Popen", side_effect=slow_spawn), \
                patch.object(capture, "_wait_private_control_process",
                             side_effect=lambda _process, timeout, _description: waits.append(timeout) or 0):
            capture.run_captured_command(["private-control"], {}, *budget, capture_root=self.capture_root, **deadline)
        return waits[0]

    def test_absolute_deadline_wait_gets_only_the_budget_remaining_after_launch(self):
        remaining = self.launch_and_record_wait(None, deadline=time.monotonic() + 1.0)
        self.assertGreater(remaining, 0)
        self.assertLessEqual(remaining, 0.7)

    def test_relative_timeout_callers_keep_a_full_post_launch_budget(self):
        self.assertEqual(self.launch_and_record_wait(3), 3)
        with patch.object(capture.subprocess, "Popen") as popen:
            for budget in ((3, time.monotonic() + 3), (None, None)):
                with self.subTest(budget=budget), self.assertRaisesRegex(Exception, "exactly one of timeout or deadline"):
                    capture.run_captured_command(["private-control"], {}, budget[0],
                                                 capture_root=self.capture_root, deadline=budget[1])
            popen.assert_not_called()


class PublicStatusObserverTests(unittest.TestCase):
    def test_contended_capture_lock_past_the_orchestrator_deadline_launches_nothing(self):
        self.capture_root = set_up_private_capture_root(self)
        observe = disposal_observer.public_status_observer(
            Path("/install/delegate"), Path("/owned/state"), {}, capture_root=self.capture_root)
        with patch.object(capture.subprocess, "Popen", side_effect=AssertionError("launched")) as popen:
            release = hold_capture_start_lock(self, 2)
            try:
                with self.assertRaisesRegex(TimeoutError, "while waiting to launch"):
                    observe(TASK_ID, time.monotonic() + 0.2)
            finally:
                release()
        popen.assert_not_called()

    def test_observer_runs_one_bounded_public_status_and_checks_its_identity(self):
        replies = iter([{"task_id": TASK_ID, "root_id": ROOT_ID}, {"task_id": OTHER_TASK_ID, "root_id": ROOT_ID},
                        {"task_id": TASK_ID}])
        with patch.object(disposal_observer, "run_json", side_effect=lambda *_a, **_k: next(replies)) as run:
            observe = disposal_observer.public_status_observer(
                Path("/install/delegate"), Path("/owned/state"), {"PATH": "/bin"}, capture_root="capture")
            self.assertEqual(observe(TASK_ID, 7.5), ROOT_ID)
            with self.assertRaisesRegex(RuntimeError, "different task"):
                observe(TASK_ID, 7.5)
            with self.assertRaisesRegex(RuntimeError, "omitted its root identity"):
                observe(TASK_ID, 7.5)
        # The orchestrator's absolute deadline passes through unchanged; no relative budget is rebuilt.
        run.assert_any_call(
            Path("/install/delegate"), {"PATH": "/bin"}, ["--root", "/owned/state", "status", TASK_ID, "--json"],
            timeout=None, phase="managed-runner-observation", capture_root="capture", deadline=7.5)


if __name__ == "__main__":
    unittest.main()
