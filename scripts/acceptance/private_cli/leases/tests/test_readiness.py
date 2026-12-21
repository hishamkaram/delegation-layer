"""Require a bounded readiness recheck before root removal."""

from pathlib import Path
import shutil
import time
import unittest
import unittest.mock
from unittest.mock import patch
import sys

repository_root = str(Path(__file__).resolve().parents[5])
if repository_root not in sys.path:
    sys.path.insert(0, repository_root)

from scripts.acceptance.directories import operations as directories_operations
from scripts.acceptance.private_cli.tests.ownership import _release_live_directory_tokens
from scripts.acceptance.private_cli.leases import disposal as leases
from scripts.acceptance.private_cli.noexec import custody as noexec_state
from scripts.acceptance.private_cli import root_cleanup as root_cleanup
from scripts.acceptance.private_cli import supervisor as supervisor
from scripts.acceptance.private_cli.leases.tests.disposal import DisposalFixture
from scripts.acceptance.private_cli.leases.tests.disposal import POOL_ID
from scripts.acceptance.private_cli.leases.tests.disposal import _closure


class RecheckDeadlineTests(DisposalFixture):
    """The under-lease recheck shares the one deadline even when every outside wait is clear."""

    PENDING = ("/pool/views/late-owner",)
    # Far more readiness reads than one bounded refusal needs; reaching it means the loop ignores the deadline.
    PROBE_LIMIT = 50

    def run_ready(self, inside_results, action, budget):
        """Drive the real run_when_disposal_ready: outside reads are clear, under-lease reads follow inside_results."""
        clock = [0.0]
        reads = []

        def monotonic():
            clock[0] += 1.0
            return clock[0]

        def pending(_closure, _owned_roots):
            reads.append(self.lease_held())
            if len(reads) > self.PROBE_LIMIT:
                raise AssertionError("readiness loop did not observe the shared deadline")
            if not reads[-1]:
                return ()
            return inside_results[min(reads.count(True), len(inside_results)) - 1]

        closure = _closure()
        with patch.object(supervisor, "authorize_managed_lifetime_closure", return_value=closure), \
                patch.object(supervisor, "custody_release_pending", side_effect=pending), \
                patch.object(supervisor.time, "monotonic", side_effect=monotonic), \
                patch.object(supervisor.time, "sleep"):
            # Every clock read advances one tick, so the budget counts reads, lease lock waits included.
            deadline = supervisor.time.monotonic() + budget
            try:
                return supervisor.run_when_disposal_ready(self.state, (), (self.state,), deadline, action), reads
            finally:
                self.assertFalse(self.lease_held())

    def test_pending_recheck_past_the_deadline_refuses_without_the_lease_or_action(self):
        action = unittest.mock.Mock()
        with self.assertRaisesRegex(RuntimeError, "custody release remained pending .*/pool/views/late-owner"):
            self.run_ready([self.PENDING], action, budget=3)
        action.assert_not_called()

    def test_pending_recheck_that_clears_before_the_deadline_runs_the_action_once(self):
        action = unittest.mock.Mock(side_effect=lambda closure: (self.lease_held(), closure))
        (held, closure), reads = self.run_ready([self.PENDING, ()], action, budget=self.PROBE_LIMIT)
        action.assert_called_once()
        self.assertTrue(held)
        self.assertEqual(closure, _closure())
        self.assertEqual(reads, [False, True, False, True])


class RootRemovalReadinessTests(DisposalFixture):
    def remove(self, closure):
        owner = directories_operations.DirectoryOwner()
        token = owner.adopt_created("private root", self.root, self.parent)
        entries = owner.transfer()
        with patch.object(root_cleanup, "authorize_managed_lifetime_closure", return_value=closure), \
                leases.DisposalLeases() as disposal:
            try:
                root_cleanup.remove_private_acceptance_root(
                    token, entries, managed_state_roots=((self.state, ()),), disposal=disposal,
                    deadline=time.monotonic() + 5,
                )
            finally:
                _release_live_directory_tokens(entries)

    def test_released_owned_pool_allows_removal(self):
        self.remove(_closure((self.pool(self.state / ".custody"), POOL_ID)))
        self.assertFalse(self.root.exists())

    def test_pending_views_keep_every_root_byte(self):
        pool = self.pool(self.state / ".custody", owners=("owner",))
        before = self.snapshot()
        with patch.object(root_cleanup, "rollback_owned_directories") as rollback:
            with self.assertRaisesRegex(RuntimeError, "pending before root removal: 1 owner namespaces"):
                self.remove(_closure((pool, POOL_ID)))
            rollback.assert_not_called()
        self.assertEqual(self.snapshot(), before)

    def test_invalid_pool_with_empty_views_keeps_every_root_byte(self):
        for pool, message in self.invalid_pools(self.state):
            before = self.snapshot()
            with self.subTest(pool=pool.name), patch.object(root_cleanup, "rollback_owned_directories") as rollback:
                with self.assertRaisesRegex(RuntimeError, message):
                    self.remove(_closure((pool, POOL_ID)))
                rollback.assert_not_called()
            self.assertEqual(self.snapshot(), before)

    def test_foreign_pool_is_refused_unread(self):
        foreign = self.pool(self.base / "foreign", owners=("owner",))
        with patch.object(noexec_state, "_pool_marker_id") as marker, \
                patch.object(root_cleanup, "rollback_owned_directories") as rollback:
            with self.assertRaisesRegex(RuntimeError, "outside the fixture-owned roots"):
                self.remove(_closure((foreign, POOL_ID)))
            marker.assert_not_called()
            rollback.assert_not_called()
        self.assertTrue(self.root.is_dir())
        shutil.rmtree(foreign)


if __name__ == "__main__":
    unittest.main()
