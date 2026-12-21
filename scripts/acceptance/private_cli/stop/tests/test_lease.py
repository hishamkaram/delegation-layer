"""Require live worker leases before stop."""

from pathlib import Path
import tempfile
import unittest
from unittest.mock import patch
import sys

repository_root = str(Path(__file__).resolve().parents[5])
if repository_root not in sys.path:
    sys.path.insert(0, repository_root)

from scripts.acceptance.private_cli.stop import scenario as stop_impl
from scripts.acceptance.private_cli.stop.tests.evidence import LIVE_LEASE_OBSERVATION_SECONDS
from scripts.acceptance.private_cli.stop.tests.evidence import ROOT
from scripts.acceptance.private_cli.stop.tests.evidence import TASK


class DefaultStopLiveLeaseTests(unittest.TestCase):
    def setUp(self):
        temporary = tempfile.TemporaryDirectory(prefix="delegate-live-lease-")
        self.addCleanup(temporary.cleanup)
        self.root = Path(temporary.name).resolve()
        self.lifetime = self.root / "tasks" / TASK / "lifetime"
        self.lifetime.mkdir(parents=True)
        self.clock = 1000.0
        self.sleeps = []
        self.waits = []

    def sleep(self, seconds):
        self.sleeps.append(seconds)
        self.clock += seconds

    def observe(self, specifications=(), cohort=None):
        response = {"task_id": TASK, "root_id": ROOT}
        with patch.object(stop_impl.time, "monotonic", side_effect=lambda: self.clock), \
                patch.object(stop_impl.time, "sleep", side_effect=self.sleep), \
                patch.object(stop_impl, "wait_for_pueue_state", side_effect=lambda *a, **k: self.waits.append(a)), \
                patch.object(stop_impl, "capacity_lease_specifications", return_value=list(specifications)) as records, \
                patch.object(stop_impl.LiveFIFOLeaseCohort, "acquire", return_value=cohort):
            result = stop_impl.default_stop_live_lease(
                "client", "config", {}, self.root, response, self.root / "waiters", "n" * 32,
                capture_root=self.capture_root if hasattr(self, "capture_root") else None,
            )
        self.records = records
        return result

    def test_an_already_terminated_task_without_a_launch_fails_immediately(self):
        (self.lifetime / "terminated.json").write_text("{}")
        with self.assertRaisesRegex(RuntimeError, "termination record appeared before live lease: " + TASK):
            self.observe()
        self.assertEqual(self.sleeps, [])
        self.assertEqual(len(self.waits), 1)

    def test_a_dangling_termination_symlink_is_still_a_presence_fault(self):
        (self.lifetime / "terminated.json").symlink_to(self.root / "missing")
        with self.assertRaisesRegex(RuntimeError, "termination record appeared before live lease"):
            self.observe()
        self.assertEqual(self.sleeps, [])

    def test_a_termination_record_that_appears_while_polling_fails_on_the_next_pass(self):
        real_sleep = self.sleep

        def sleep_then_terminate(seconds):
            real_sleep(seconds)
            (self.lifetime / "terminated.json").write_text("{}")

        with patch.object(self, "sleep", side_effect=sleep_then_terminate):
            with self.assertRaisesRegex(RuntimeError, "termination record appeared before live lease"):
                self.observe()
        self.assertEqual(len(self.sleeps), 1)

    def test_without_termination_the_bounded_observation_deadline_is_unchanged(self):
        with self.assertRaisesRegex(RuntimeError, "did not reach a live lease before its bounded observation deadline"):
            self.observe()
        self.assertAlmostEqual(sum(self.sleeps), LIVE_LEASE_OBSERVATION_SECONDS)
        self.assertEqual(max(self.sleeps), 0.05)

    def test_a_live_candidate_wins_over_a_termination_record(self):
        (self.lifetime / "terminated.json").write_text("{}")
        specification = {"task_id": TASK, "root_id": ROOT, "pid": 7}
        class Cohort:
            checks = 0

            def assert_live(self):
                self.checks += 1

        cohort = Cohort()
        with patch.object(stop_impl, "lease_candidate_specifications", side_effect=lambda value: value):
            found, acquired, lease = self.observe([specification], cohort)
        self.assertIs(found, specification)
        self.assertIs(acquired, cohort)
        self.assertEqual(cohort.checks, 1)
        self.assertEqual(self.sleeps, [])
        self.assertEqual(set(lease), {"observed_at_unix_ns", "acquire_elapsed_ns"})
