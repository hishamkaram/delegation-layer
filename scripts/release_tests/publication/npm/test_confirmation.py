"""Bound confirmation retries without a second publish."""

from __future__ import annotations

from pathlib import Path
import sys
import unittest

if __package__ in (None, ""):
    sys.path.insert(0, str(Path(__file__).resolve().parents[4]))

from scripts.acceptance.processes.control.contracts import BoundedCommandError
from scripts.acceptance.processes.control.contracts import CommandFailure
from scripts.release_verification.publication.confirmation import CONFIRMATION_INTERVAL_SECONDS
from scripts.acceptance.evidence.source import MAX_OUTPUT
from scripts.acceptance.evidence.source import VerificationError
from scripts.release_verification.published.registry import npm_integrity
from scripts.release_tests.publication.npm.fixture import OTHER_COMMIT, VERSIONS, CONFIRM_VERSIONS, CONFIRM_ROUND, Fault, NpmDeliveryCase, LATEST, PUBLISH, CONFIRM_METADATA, CONFIRM_LATEST


class ConfirmationTests(NpmDeliveryCase):
    """Read-only rounds after a known successful publish; nothing is published or tagged again."""

    def assert_one_publish_succeeded(self) -> None:
        publishes = [record for record in self.receipt["commands"] if record["name"] == PUBLISH]
        self.assertEqual([record["exit_code"] for record in publishes], [0])
        self.assertFalse(any("dist-tag" in entry["argv"] for entry in self.log()))

    def test_unlisted_then_stale_latest_then_target_latest_confirms(self):
        self.edit(lambda state: state.update(hide_listings=1, stale_latest=1))
        identity = self.deliver()
        self.assertEqual(self.calls, [VERSIONS, LATEST, PUBLISH, CONFIRM_VERSIONS, *CONFIRM_ROUND, *CONFIRM_ROUND])
        self.assertEqual(self.sleeps, [CONFIRMATION_INTERVAL_SECONDS] * 2)
        self.assertEqual(identity.integrity, npm_integrity(self.data))
        self.assert_one_publish_succeeded()

    def visibility(self, *, listed_after=0, latest_after=0, costs=None):
        """Registry replies follow elapsed time; command cost is charged before its reply."""
        def before(name):
            self.clock.elapsed += (costs or {}).get(name, 0)
            if name == CONFIRM_VERSIONS and self.clock.elapsed < listed_after:
                self.edit(lambda state: state.update(hide_listings=1))
            if name == CONFIRM_LATEST and self.clock.elapsed < latest_after:
                self.edit(lambda state: state.update(stale_latest=1))
        return before

    def test_registry_visibility_after_four_minutes_confirms_without_republishing(self):
        for field in ("listed_after", "latest_after"):
            with self.subTest(field=field):
                self.reset()
                identity = self.deliver(before=self.visibility(**{field: 240}))
                self.assertEqual(identity.integrity, npm_integrity(self.data))
                self.assertEqual(self.round_starts, list(range(0, 241, 10)))
                self.assert_one_publish_succeeded()

    def test_expired_window_is_pending_without_a_pointless_final_pause(self):
        self.refused("candidate_npm_confirmation_pending", before=self.visibility(listed_after=1000))
        self.assertEqual(self.round_starts, list(range(0, 600, 10)))
        self.assertEqual(self.sleeps, [10] * 59)
        self.assertEqual(self.clock.elapsed, 590)
        self.assert_one_publish_succeeded()

    def test_varying_read_cost_consumes_the_same_window(self):
        for field, costs, starts, end in (
                ("listed_after", {CONFIRM_VERSIONS: 7}, list(range(0, 596, 17)), 602),
                ("latest_after", {CONFIRM_VERSIONS: 2, CONFIRM_METADATA: 3, CONFIRM_LATEST: 5},
                 list(range(0, 581, 20)), 590)):
            with self.subTest(field=field):
                self.reset()
                self.refused("candidate_npm_confirmation_pending",
                             before=self.visibility(**{field: 1000}, costs=costs))
                self.assertEqual(self.round_starts, starts)
                self.assertEqual(self.clock.elapsed, end)
                self.assert_one_publish_succeeded()

    def test_prepublication_time_does_not_consume_confirmation_window(self):
        self.clock.elapsed = 900
        hook = self.visibility(listed_after=2140, costs={VERSIONS: 200, LATEST: 200, PUBLISH: 600})
        self.deliver(before=hook)
        self.assertEqual(self.round_starts, list(range(1900, 2141, 10)))
        self.assert_one_publish_succeeded()

    def test_sleep_rechecks_deadline_before_admitting_another_round(self):
        for oversleep in (590, 591):
            with self.subTest(oversleep=oversleep):
                self.reset()
                self.clock.oversleep = oversleep
                self.refused("candidate_npm_confirmation_pending", before=self.visibility(listed_after=1000))
                self.assertEqual(self.round_starts, [0])
                self.assertEqual(self.sleeps, [10])
                self.assertEqual(self.clock.elapsed, 10 + oversleep)
                self.assert_one_publish_succeeded()

    def test_last_admitted_round_keeps_full_read_budgets_and_can_finish_late(self):
        hook = self.visibility(listed_after=590)

        def before(name):
            if name.startswith("candidate-npm-confirm") and self.clock.elapsed >= 590:
                self.clock.elapsed += 60
            hook(name)

        self.deliver(before=before)
        self.assertEqual(self.round_starts, list(range(0, 600, 10)))
        self.assertEqual(self.clock.elapsed, 770)
        self.assertTrue(self.read_timeouts)
        self.assertEqual(set(self.read_timeouts), {60})
        self.assert_one_publish_succeeded()

    def test_command_timeout_remains_a_hard_fault_after_successful_publish(self):
        injected = VerificationError("command_timeout", CONFIRM_METADATA)
        with self.assertRaises(VerificationError) as caught:
            self.deliver(inject={CONFIRM_METADATA: injected})
        self.assertEqual(self.calls, [VERSIONS, LATEST, PUBLISH, CONFIRM_VERSIONS, CONFIRM_METADATA])
        self.assertEqual(self.sleeps, [])
        self.assert_one_publish_succeeded()
        self.assert_retained(caught.exception, injected)

    def test_errors_and_conflicts_stop_the_first_or_a_later_round(self):
        cases = (
            ("malformed listing", {}, Fault("versions", output="not json", exit=0, after=1),
             "candidate_npm_versions_invalid", [CONFIRM_VERSIONS], 0),
            ("failed later listing", {"hide_listings": 1}, Fault("versions", after=2),
             "command_failed", [CONFIRM_VERSIONS, CONFIRM_VERSIONS], 1),
            ("metadata not found", {}, Fault("metadata", output='{"error":{"code":"E404"}}'),
             "command_failed", [CONFIRM_VERSIONS, CONFIRM_METADATA], 0),
            ("oversized metadata", {}, Fault("metadata", output=" " * (MAX_OUTPUT + 1), exit=0),
             "command_output_exceeded", [CONFIRM_VERSIONS, CONFIRM_METADATA], 0),
            ("conflicting bytes", {"hide_listings": 1, "publish_override": self.identity(b"other bytes")}, None,
             "candidate_npm_conflict", [CONFIRM_VERSIONS, CONFIRM_VERSIONS, CONFIRM_METADATA], 1),
            ("conflicting revision", {"publish_override": self.identity(self.data, gitHead=OTHER_COMMIT)}, None,
             "npm_package_revision_mismatch", [CONFIRM_VERSIONS, CONFIRM_METADATA], 0),
            ("malformed later latest", {"stale_latest": 1}, Fault("latest", output='"next"', exit=0, after=2),
             "npm_latest_invalid", [*CONFIRM_ROUND, *CONFIRM_ROUND], 1),
        )
        for label, change, fault, code, rounds, pauses in cases:
            with self.subTest(case=label):
                self.reset()
                self.edit(lambda state, change=change: state.update(change))
                if fault is not None:
                    self.fault(fault)
                self.refused(code)
                self.assertEqual(self.calls, [VERSIONS, LATEST, PUBLISH, *rounds])
                self.assertEqual(self.sleeps, [CONFIRMATION_INTERVAL_SECONDS] * pauses)
                self.assert_one_publish_succeeded()

    def test_unknown_confirmation_read_stops_and_retains_the_tree(self):
        self.edit(lambda state: state.update(hide_listings=1))
        injected = BoundedCommandError(CommandFailure.TIMEOUT)
        with self.assertRaises(BoundedCommandError) as caught:
            self.deliver(inject={CONFIRM_METADATA: injected})
        self.assertEqual(self.calls, [VERSIONS, LATEST, PUBLISH, CONFIRM_VERSIONS, CONFIRM_VERSIONS,
                                      CONFIRM_METADATA])
        self.assertEqual(self.sleeps, [CONFIRMATION_INTERVAL_SECONDS])
        self.assert_retained(caught.exception, injected)


if __name__ == "__main__":
    unittest.main()
