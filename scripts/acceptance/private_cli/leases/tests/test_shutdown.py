"""Verify shutdown excludes competing disposal and predecessor leases."""

import fcntl
import os
from pathlib import Path
import time
import unittest
import unittest.mock
from unittest.mock import patch
import sys

repository_root = str(Path(__file__).resolve().parents[5])
if repository_root not in sys.path:
    sys.path.insert(0, repository_root)

from scripts.acceptance.private_cli.noexec.tests.pool import create_private_pool_directory
from scripts.acceptance.private_cli.fixture.lifetime import SupervisorCleanup
from scripts.acceptance.private_cli.leases import transition as fixture_transition
from scripts.acceptance.private_cli import supervisor as supervisor
from scripts.acceptance.private_cli.leases.tests.disposal import DisposalFixture
from scripts.acceptance.private_cli.leases.tests.disposal import POOL_ID
from scripts.acceptance.private_cli.leases.tests.disposal import POOL_VIEWS
from scripts.acceptance.private_cli.leases.tests.disposal import ROOT_ID
from scripts.acceptance.private_cli.leases.tests.disposal import WITNESS_TIMEOUT_SECONDS
from scripts.acceptance.private_cli.leases.tests.disposal import _closure


class LeasedShutdownTests(DisposalFixture):
    def test_closed_released_scope_follows_the_exact_lease_order(self):
        closure = _closure((self.pool(self.state / ".custody"), POOL_ID))
        with self.native_edges([closure, closure]):
            self.assertIs(self.shutdown(), closure)
        # Closure outside the lease, then the read-only recheck, shutdown and endpoint proof under it.
        self.assertEqual(self.events, [
            ("closure", False), ("closure", True), ("shutdown", True), ("endpoint-closed", True)])

    def test_pending_views_send_no_shutdown_and_name_the_owner(self):
        pool = self.pool(self.state / ".custody", owners=("task-owner",))
        closure = _closure((pool, POOL_ID))
        with self.native_edges([closure]), \
                self.assertRaisesRegex(RuntimeError, "1 owner namespaces: .*/views/task-owner"):
            self.shutdown(timeout=0.2)
        self.assertEqual(self.events, [("closure", False)])

    def test_release_progresses_outside_the_exclusive_lease(self):
        pool = self.pool(self.state / ".custody", owners=("inspection-owner",))
        closure = _closure((pool, POOL_ID))
        maintenance = self.bootstrap_maintenance(lambda: (pool / POOL_VIEWS / "inspection-owner").rmdir())
        with self.native_edges([closure, closure]):
            maintenance.start()
            self.shutdown()
        names = [name for name, _held in self.events]
        self.assertLess(names.index("maintenance"), self.events.index(("closure", True)))
        self.assertEqual(self.events[-3:], [("closure", True), ("shutdown", True), ("endpoint-closed", True)])

    def test_pending_under_the_recheck_leaves_the_lease_before_the_next_wait(self):
        pool = self.pool(self.state / ".custody")
        closure = _closure((pool, POOL_ID))
        late_owner = pool / POOL_VIEWS / "late-owner"
        maintenance = self.bootstrap_maintenance(late_owner.rmdir)
        calls = []

        def appears_under_lease():
            calls.append(1)
            if len(calls) == 2:
                create_private_pool_directory(late_owner)
                maintenance.start()
            return closure

        with self.native_edges([closure] * 4):
            with patch.object(supervisor, "authorize_managed_lifetime_closure",
                              side_effect=lambda *_a: (self.record("closure"), appears_under_lease())[1]):
                self.shutdown()
        # Maintenance can take its shared lock only after the pending recheck left the lease.
        names = [name for name, _held in self.events]
        self.assertEqual(self.events[:2], [("closure", False), ("closure", True)])
        self.assertLess(1, names.index("maintenance"))
        self.assertEqual(names.count("shutdown"), 1)
        self.assertLess(names.index("maintenance"), names.index("shutdown"))
        self.assertEqual(self.events[-2:], [("shutdown", True), ("endpoint-closed", True)])

    def test_concrete_pool_fault_retains_without_retry(self):
        cases = (
            (_closure((self.pool(self.state / "mismatch", pool_id="d" * 64), POOL_ID)), "marker does not match"),
            (_closure((self.state / "missing", POOL_ID)), "unreadable"),
            (_closure((self.pool(self.state / "no-views", views=False), POOL_ID)), "fixture layout assertion"),
            (_closure((self.pool(self.base / "foreign"), POOL_ID)), "outside the fixture-owned roots"),
            (_closure((self.pool(self.state / "shared"), POOL_ID), (self.state / "shared", "e" * 64)),
             "conflicting identities"),
        )
        for closure, message in cases:
            self.events.clear()
            with self.subTest(message=message), self.native_edges([closure]):
                started = time.monotonic()
                with self.assertRaisesRegex(RuntimeError, message):
                    self.shutdown()
                self.assertLess(time.monotonic() - started, WITNESS_TIMEOUT_SECONDS / 2)
                self.assertEqual(self.events, [("closure", False)])

    def test_invalid_pool_with_empty_views_sends_no_shutdown(self):
        for pool, message in self.invalid_pools(self.state):
            self.events.clear()
            closure = _closure((pool, POOL_ID))
            # A second reply lets a reader that wrongly reports ready reach the shutdown this refuses.
            with self.subTest(pool=pool.name), self.native_edges([closure, closure]):
                started = time.monotonic()
                with self.assertRaisesRegex(RuntimeError, message):
                    self.shutdown()
                # A concrete fault refuses at once; it never waits out the deadline as pending release.
                self.assertLess(time.monotonic() - started, WITNESS_TIMEOUT_SECONDS / 2)
                self.assertEqual(self.events, [("closure", False)])

    def test_aliased_pool_root_is_never_released(self):
        real = self.pool(self.state / "real")
        alias = self.state / "alias"
        alias.symlink_to(real, target_is_directory=True)
        with self.native_edges([_closure((alias, POOL_ID))]), self.assertRaisesRegex(RuntimeError, "not canonical"):
            self.shutdown()

    def test_fallback_pool_in_the_execution_temporary_root_is_read_only(self):
        execution = self.root / "tmp"
        pool = self.pool(execution / "fallback-pool")
        closure = _closure((pool, POOL_ID))
        before = self.snapshot()
        with self.native_edges([closure, closure]):
            self.shutdown(env={"TMPDIR": str(execution)})
        self.assertEqual(self.snapshot(), before)

    def test_deliberately_stopped_closed_lifetimes_need_no_queue_done_row(self):
        # A user stop or natural budget ends Killed in the queue; canonical closure alone authorizes.
        stopped = {"root_id": ROOT_ID, "inspections": {}, "tasks": {"f" * 32: {"registration": {}}}}
        with self.native_edges([stopped, stopped]):
            self.assertIs(self.shutdown(), stopped)
        self.assertIn(("shutdown", True), self.events)

    def test_one_deadline_bounds_a_contended_lease(self):
        closure = _closure((self.pool(self.state / ".custody"), POOL_ID))
        holder = os.open(self.state / ".supervisor" / "transition.lock", os.O_RDWR)
        self.addCleanup(os.close, holder)
        fcntl.flock(holder, fcntl.LOCK_EX)
        with self.native_edges([closure]):
            started = time.monotonic()
            with self.assertRaisesRegex(RuntimeError, "historical seed lifecycle lock"):
                self.shutdown(timeout=0.3)
            # The default per-lock wait is 30 s; the shutdown's one deadline bounds it instead.
            self.assertLess(time.monotonic() - started, WITNESS_TIMEOUT_SECONDS)
        self.assertNotIn("shutdown", [name for name, _held in self.events])

    def test_shutdown_inside_a_held_transition_lease_is_refused(self):
        closure = _closure((self.pool(self.state / ".custody"), POOL_ID))
        with self.native_edges([closure]), fixture_transition.private_fixture_transition(self.state):
            with self.assertRaisesRegex(RuntimeError, "historical seed lifecycle lock"):
                self.shutdown(timeout=0.3)
        self.assertNotIn("shutdown", [name for name, _held in self.events])

    def test_pending_ledger_entry_is_kept_on_readiness_refusal(self):
        pool = self.pool(self.state / ".custody", owners=("owner",))
        config = self.state / ".supervisor" / "pueue.yml"
        config.write_text("shared: {}\n")
        pending: SupervisorCleanup = {"delegate": Path("delegate"), "client": Path("client"), "config": config,
                                      "env": {}, "state": self.state, "task_ids": []}
        ledger = [pending]
        with self.native_edges([_closure((pool, POOL_ID))]), patch.object(supervisor.time, "monotonic",
                                                                         side_effect=[0, 31]):
            with self.assertRaisesRegex(RuntimeError, "custody release remained pending"):
                supervisor.shutdown_pending_private_supervisor(pending, ledger, capture_root=None)
        self.assertEqual(ledger, [pending])
        config.unlink()
        with self.native_edges([_closure((pool, POOL_ID))]), patch.object(supervisor.time, "monotonic",
                                                                         side_effect=[0, 31]):
            with self.assertRaisesRegex(RuntimeError, "custody release remained pending"):
                supervisor.shutdown_pending_private_supervisor(pending, ledger, capture_root=None)
        self.assertEqual(ledger, [pending])


class PredecessorLeaseTests(DisposalFixture):
    def test_predecessor_shutdown_takes_one_lease_and_rechecks_its_backup(self):
        closure = _closure((self.pool(self.state / ".custody"), POOL_ID))
        backup = self.state / ".supervisor" / "pueue.yml.predecessor"
        handle = backup.open("w+b")
        self.addCleanup(handle.close)
        handle.write(b"backup\n")
        handle.flush()
        target = supervisor.PredecessorShutdownTarget(
            config=self.state / ".supervisor" / "pueue.yml", state=self.state, backup=backup,
            backup_handle=handle, backup_content=b"backup\n", pid=123, endpoint=Path("/run/s"),
            socket_identity=(1, 2))
        checks = []
        with self.native_edges([closure, closure]), \
                patch.object(supervisor, "predecessor_closed", return_value=False), \
                patch.object(supervisor, "predecessor_shutdown_evidence", return_value=(123, Path("/run/s"), (1, 2))), \
                patch.object(supervisor, "require_predecessor_backup",
                             side_effect=lambda bound: checks.append((bound, self.lease_held()))):
            disposition = supervisor.shutdown_predecessor_supervisor("client", target, {}, timeout=5, capture_root=None)
        self.assertEqual(disposition, supervisor.PREDECESSOR_SHUT_DOWN)
        # One lease: closure outside it, then the recheck, both backup checks and the shutdown under it.
        self.assertEqual(self.events, [
            ("closure", False), ("closure", True), ("shutdown", True), ("endpoint-closed", True)])
        self.assertEqual(checks, [(target, True), (target, True)])


if __name__ == "__main__":
    unittest.main()
