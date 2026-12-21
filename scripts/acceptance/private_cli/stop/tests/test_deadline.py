"""Check stop budgets against the recorded deadline."""

from pathlib import Path
import unittest
import sys

repository_root = str(Path(__file__).resolve().parents[5])
if repository_root not in sys.path:
    sys.path.insert(0, repository_root)

from scripts.acceptance.private_cli import configuration as private_cli_configuration
from scripts.acceptance.private_cli.stop import scenario as stop_impl
from scripts.acceptance.private_cli.stop.tests.evidence import BUDGET_DEADLINE
from scripts.acceptance.private_cli.stop.tests.evidence import BUDGET_DEADLINE_NS
from scripts.acceptance.private_cli.stop.tests.evidence import CLOSURE_WAIT_SECONDS
from scripts.acceptance.private_cli.stop.tests.evidence import LIVE_LEASE_OBSERVATION_SECONDS
from scripts.acceptance.private_cli.stop.tests.evidence import PUEUE_RUNNING_WATCH_SECONDS
from scripts.acceptance.private_cli.stop.tests.evidence import TASK
from scripts.acceptance.private_cli.stop.tests.evidence import _budget_closure


def _seconds(duration):
    """Parse the fixture's Go-style durations (ms, s, m) without a second policy engine."""
    for unit, scale in (("ms", 0.001), ("s", 1), ("m", 60)):
        if duration.endswith(unit):
            return int(duration[: -len(unit)]) * scale
    raise ValueError("unsupported fixture duration: " + duration)


class DefaultStopBudgetTests(unittest.TestCase):
    def test_user_stop_budget_outlives_lease_observation_and_closure_wait(self):
        self.assertEqual(private_cli_configuration.DEFAULT_STOP_TASK_BUDGET, "5m")
        self.assertGreater(
            _seconds(private_cli_configuration.DEFAULT_STOP_TASK_BUDGET), LIVE_LEASE_OBSERVATION_SECONDS + CLOSURE_WAIT_SECONDS
        )

    def test_budget_fixture_allowance_covers_both_setup_watch_windows(self):
        # A fixture allowance, not a native startup guarantee: Pueue Running watch plus lease watch plus margin.
        self.assertEqual(private_cli_configuration.DEFAULT_STOP_BUDGET, "90s")
        self.assertGreater(
            _seconds(private_cli_configuration.DEFAULT_STOP_BUDGET), PUEUE_RUNNING_WATCH_SECONDS + LIVE_LEASE_OBSERVATION_SECONDS
        )
        self.assertNotEqual(private_cli_configuration.DEFAULT_STOP_BUDGET, private_cli_configuration.DEFAULT_STOP_TASK_BUDGET)


class BudgetDeadlinePolicyTests(unittest.TestCase):
    def test_lease_must_be_observed_strictly_before_the_recorded_deadline(self):
        self.assertEqual(stop_impl.budget_deadline_ns(BUDGET_DEADLINE, BUDGET_DEADLINE_NS - 1, TASK), BUDGET_DEADLINE_NS)
        for observed in (BUDGET_DEADLINE_NS, BUDGET_DEADLINE_NS + 1):
            with self.subTest(observed=observed), self.assertRaisesRegex(RuntimeError, "strictly before its budget deadline"):
                stop_impl.budget_deadline_ns(BUDGET_DEADLINE, observed, TASK)

    def test_deadline_keeps_sub_microsecond_precision(self):
        deadline = "2026-10-14T00:00:01.000000001Z"
        self.assertEqual(stop_impl.budget_deadline_ns(deadline, BUDGET_DEADLINE_NS, TASK), BUDGET_DEADLINE_NS + 1)
        with self.assertRaisesRegex(RuntimeError, "strictly before"):
            stop_impl.budget_deadline_ns(deadline, BUDGET_DEADLINE_NS + 1, TASK)

    def test_malformed_or_missing_deadline_and_non_integer_observation_are_refused(self):
        for deadline, observed in ((None, 1), ("2026-10-14 00:00:01", 1), (BUDGET_DEADLINE, None), (BUDGET_DEADLINE, True)):
            with self.subTest(deadline=deadline, observed=observed), self.assertRaises(RuntimeError):
                stop_impl.budget_deadline_ns(deadline, observed, TASK)

    def test_closure_watch_is_remaining_time_plus_the_fixed_allowance(self):
        self.assertEqual(stop_impl.budget_closure_watch_seconds(BUDGET_DEADLINE_NS, BUDGET_DEADLINE_NS - 40 * 10**9), 70)
        self.assertEqual(stop_impl.budget_closure_watch_seconds(BUDGET_DEADLINE_NS, BUDGET_DEADLINE_NS), 30)
        self.assertEqual(stop_impl.budget_closure_watch_seconds(BUDGET_DEADLINE_NS, BUDGET_DEADLINE_NS + 5 * 10**9), 30)

    def test_termination_at_or_after_the_deadline_is_accepted_and_before_is_refused(self):
        for terminated_at in (BUDGET_DEADLINE, "2026-10-14T00:00:01.000000001Z"):
            with self.subTest(terminated_at=terminated_at):
                evidence = stop_impl.budget_closure_evidence(
                    _budget_closure(terminated_at=terminated_at), TASK, BUDGET_DEADLINE
                )
                self.assertEqual(evidence["budget_deadline"]["deadline"], BUDGET_DEADLINE)
                self.assertEqual(evidence["termination"]["cause"], "budget")
        with self.assertRaisesRegex(RuntimeError, "recorded before its deadline"):
            stop_impl.budget_closure_evidence(
                _budget_closure(terminated_at="2026-10-14T00:00:00.999999999Z"), TASK, BUDGET_DEADLINE
            )

    def test_mismatched_deadline_and_no_launch_closures_are_refused(self):
        with self.assertRaisesRegex(RuntimeError, "deadline differs from the observed budget deadline"):
            stop_impl.budget_closure_evidence(_budget_closure(deadline="2026-10-14T00:00:03Z"), TASK, BUDGET_DEADLINE)
        with self.assertRaises(RuntimeError):
            stop_impl.budget_closure_evidence(_budget_closure(launches=()), TASK, BUDGET_DEADLINE)

    def test_a_user_stop_cause_is_not_budget_evidence(self):
        closure = _budget_closure()
        closure["termination"]["cause"] = "requested"
        with self.assertRaises(RuntimeError):
            stop_impl.budget_closure_evidence(closure, TASK, BUDGET_DEADLINE)
