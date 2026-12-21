"""Require public recovery before primary finalization."""

from pathlib import Path
import unittest
import unittest.mock
from unittest.mock import patch
import sys

repository_root = str(Path(__file__).resolve().parents[5])
if repository_root not in sys.path:
    sys.path.insert(0, repository_root)

from scripts.acceptance.private_cli import finalization as finalization
from scripts.acceptance.private_cli.fixture.lifetime import FixtureLifetime
from scripts.acceptance.private_cli import supervisor as supervisor
from scripts.acceptance.private_cli.leases.tests.recovery import OTHER_TASK_ID
from scripts.acceptance.private_cli.leases.tests.recovery import ObservedReadinessFixture
from scripts.acceptance.private_cli.leases.tests.disposal import POOL_ID
from scripts.acceptance.private_cli.leases.tests.disposal import POOL_VIEWS
from scripts.acceptance.private_cli.leases.tests.recovery import SupervisorClock
from scripts.acceptance.private_cli.leases.tests.recovery import TASK_ID
from scripts.acceptance.private_cli.leases.tests.disposal import _closure


class ObservedRecoveryTests(ObservedReadinessFixture):
    def test_intent_only_closure_is_refused_until_the_observer_yields_canonical_absence(self):
        self.intent_only_task()
        with self.daemon_edges(), self.assertRaisesRegex(Exception, "unregistered lifetime lacks recovered absence"):
            self.observed_shutdown(None)
        self.assertEqual(self.events, [])
        with self.daemon_edges():
            closure = self.observed_shutdown(self.observer(self.recover_absence))
        self.assertEqual(closure["tasks"][TASK_ID]["worker_wait"]["absence_proof"], "unregistered-disposed")
        # One observation outside both locks, then the shutdown under the read-only recheck's lease.
        self.assertEqual(self.observed, [(TASK_ID, False, True)])
        self.assertEqual(self.events, [("observe", False), ("shutdown", True)])

    def test_observer_success_without_canonical_proof_never_authorizes_and_never_resweeps(self):
        self.intent_only_task()
        with self.daemon_edges(), self.assertRaisesRegex(RuntimeError, "closure remained incomplete"):
            self.observed_shutdown(self.observer(), timeout=0.3)
        self.assertEqual(self.events, [("observe", False)])

    def test_held_views_release_only_after_the_observer_and_the_recheck(self):
        pool = self.pool(self.state / ".custody", owners=("task-owner",))
        closure = _closure((pool, POOL_ID))
        release = self.observer(lambda _task: (pool / POOL_VIEWS / "task-owner").rmdir())
        with self.daemon_edges(), patch.object(supervisor, "authorize_managed_lifetime_closure", return_value=closure):
            self.assertIs(self.observed_shutdown(release), closure)
        self.assertEqual(self.events, [("observe", False), ("shutdown", True)])

    def test_already_ready_scope_runs_no_observation(self):
        closure = _closure((self.pool(self.state / ".custody"), POOL_ID))
        with self.daemon_edges(), patch.object(supervisor, "authorize_managed_lifetime_closure", return_value=closure):
            self.observed_shutdown(self.observer())
        self.assertEqual(self.observed, [])
        self.assertEqual(self.events, [("shutdown", True)])

    def test_invalid_pool_with_empty_views_runs_no_observation_or_shutdown(self):
        for pool, message in self.invalid_pools(self.state):
            self.events.clear()
            self.observed.clear()
            with self.subTest(pool=pool.name):
                with self.daemon_edges(), \
                        patch.object(supervisor, "authorize_managed_lifetime_closure",
                                     return_value=_closure((pool, POOL_ID))), \
                        self.assertRaisesRegex(RuntimeError, message):
                    self.observed_shutdown(self.observer())
                self.assertEqual(self.observed, [])
                self.assertEqual(self.events, [])

    def test_wrong_root_failed_command_and_pool_faults_retain_without_shutdown(self):
        self.intent_only_task()

        def failed(_task):
            raise RuntimeError("delegate command failed: exit=1")

        cases = (
            (self.observer(self.recover_absence, root_id="e" * 32), "different root than the canonical closure"),
            (self.observer(failed), "delegate command failed"),
        )
        for observe, message in cases:
            self.events.clear()
            (self.state / "tasks" / TASK_ID / "lifetime" / "worker-wait.json").unlink(missing_ok=True)
            with self.subTest(message=message), self.daemon_edges(), self.assertRaisesRegex(RuntimeError, message):
                self.observed_shutdown(observe)
            self.assertNotIn("shutdown", [name for name, _held in self.events])
        self.observed.clear()
        foreign = _closure((self.pool(self.base / "foreign"), POOL_ID))
        with self.daemon_edges(), patch.object(supervisor, "authorize_managed_lifetime_closure", return_value=foreign), \
                self.assertRaisesRegex(RuntimeError, "outside the fixture-owned roots"):
            self.observed_shutdown(self.observer())
        # A concrete pool fault retains at once; it never reaches public repair.
        self.assertEqual(self.observed, [])

    def test_expired_budget_launches_no_further_observation_and_joins_the_started_one(self):
        self.intent_only_task()
        self.intent_only_task(OTHER_TASK_ID)
        clock = SupervisorClock()
        budget = 0.2
        finished = []

        def outlive_budget(_task):
            # The started observation consumes the whole budget before it returns.
            clock.now += budget
            finished.append(True)

        # Only the supervisor module's clock binding is controlled, so real preflight time cannot
        # spend the budget before the first observation starts.
        with self.daemon_edges(), patch.object(supervisor, "DEFAULT_DISPATCH_WORKERS", 1), \
                patch.object(supervisor, "time", clock), \
                self.assertRaisesRegex(TimeoutError, "budget expired before task " + OTHER_TASK_ID):
            self.observed_shutdown(self.observer(outlive_budget), timeout=budget, task_ids=(TASK_ID, OTHER_TASK_ID))
        self.assertEqual([task for task, _held, _left in self.observed], [TASK_ID])
        self.assertEqual(finished, [True])
        self.assertNotIn("shutdown", [name for name, _held in self.events])


class PrimaryFinalizationTests(ObservedReadinessFixture):
    def lifetime(self, observe):
        config = self.state / ".supervisor" / "pueue.yml"
        config.write_text("shared: {}\n")
        return FixtureLifetime(
            private_config=config, managed_state_roots=[(self.state, [TASK_ID])], primary_observer=observe)

    def release(self, lifetime, budget):
        errors = []
        args = unittest.mock.Mock(scenario="capacity")
        with patch.object(finalization, "PRIMARY_FINALIZATION_SECONDS", budget):
            _binding, ready, deadline, preparation_failed = finalization.release_fixture_workers(args, errors, lifetime, False)
        self.assertFalse(preparation_failed)
        return ready, deadline, errors

    def test_failed_finalization_reaches_public_recovery_before_refusing_intent_only_closure(self):
        self.intent_only_task()
        ready, _deadline, errors = self.release(self.lifetime(self.observer(self.recover_absence)), 5)
        self.assertTrue(ready)
        self.assertEqual(errors, [])
        self.assertEqual(self.observed, [(TASK_ID, False, True)])

    def test_unbound_observer_keeps_the_passive_closure_refusal(self):
        self.intent_only_task()
        ready, _deadline, errors = self.release(self.lifetime(None), 0.2)
        self.assertFalse(ready)
        self.assertRegex(str(errors[0]), "managed workers did not close .*unregistered lifetime lacks recovered absence")

    def test_primary_shutdown_shares_the_finalization_deadline_and_sends_nothing_after_it(self):
        lifetime = self.lifetime(None)
        args = unittest.mock.Mock(pueue=Path(__file__))
        errors = []
        clock = SupervisorClock()
        clock.now = 1023.9  # Adding 20 crosses a floating-point precision boundary.
        with patch.object(supervisor, "time", clock), \
                patch.object(finalization, "shutdown_terminal_private_supervisor") as shutdown:
            finalization.shutdown_primary_supervisor(
                args, errors, None, lifetime, True, False, predecessor_roots=frozenset(),
                deadline=clock.now - 1)
            shutdown.assert_not_called()
            self.assertEqual(len(errors), 1)
            self.assertRegex(str(errors[0]), "shutdown remained unverified: .*expired")
            errors.clear()
            deadline = clock.now + 20
            clock.now += 1  # Rebuilding a fresh budget must not replace the original deadline.
            finalization.shutdown_primary_supervisor(
                args, errors, None, lifetime, True, False, predecessor_roots=frozenset(),
                deadline=deadline)
        shutdown.assert_called_once()
        self.assertEqual(shutdown.call_args.kwargs["deadline"], deadline)
        self.assertEqual(errors, [])


if __name__ == "__main__":
    unittest.main()
