"""A capacity proof must observe the exact held lifetime owner for every task."""

import unittest

from scripts.acceptance.private_cli.capacity import ownership as private_cli_capacity_ownership
from scripts.acceptance.testing.lockholder import LockHolders


class PrivateLifetimeOwnerCohortTests(unittest.TestCase):
    class Cohort:
        def __init__(self):
            self.assertions = 0

        def assert_live(self):
            self.assertions += 1

    def setUp(self):
        self.holders = LockHolders(self, "delegate-owner-cohort-")
        self.lock_path = self.holders.root / "owner.lock"
        self.lock_path.touch(mode=0o600)

    def specification(self):
        return {
            "root_id": "f" * 32,
            "task_id": "a" * 32,
            "owner_lock": self.lock_path,
            "owner_sha256": "b" * 64,
            "registration_sha256": "c" * 64,
            "scope_kind": "process-group",
            "assurance": "cooperative",
            "scope_plan_sha256": "d" * 64,
            "scope_id_sha256": "e" * 64,
        }

    def test_live_owner_lock_binds_native_scope_evidence(self):
        cohort = self.Cohort()
        with self.holders.hold(self.holders.root, "owner.lock:EX", ready_timeout=5, wait_timeout=3) as holder:
            proof = private_cli_capacity_ownership.prove_lifetime_owner_cohort(
                [self.specification()], cohort,
            )
        self.assertEqual(holder.result["exit_code"], 0)

        self.assertGreaterEqual(proof["started_unix_ns"], 1)
        self.assertGreaterEqual(proof["ended_unix_ns"], proof["started_unix_ns"])
        self.assertGreaterEqual(proof["duration_ns"], 0)
        self.assertEqual(proof["lease_probe"], "exclusive-flock-contended")
        self.assertEqual(proof["counted_task_count"], 1)
        self.assertGreaterEqual(cohort.assertions, 2)
        self.assertEqual(proof["counted_tasks"], [{
            "root_id": "f" * 32,
            "task_id": "a" * 32,
            "owner_sha256": "b" * 64,
            "registration_sha256": "c" * 64,
            "scope_kind": "process-group",
            "assurance": "cooperative",
            "scope_plan_sha256": "d" * 64,
            "scope_id_sha256": "e" * 64,
            "owner_lock": {
                "device": self.lock_path.stat().st_dev,
                "inode": self.lock_path.stat().st_ino,
            },
        }])

    def test_unlocked_owner_file_cannot_prove_live_ownership(self):
        with self.assertRaisesRegex(RuntimeError, "no live lifetime owner"):
            private_cli_capacity_ownership.prove_lifetime_owner_cohort(
                [self.specification()], self.Cohort(),
            )
