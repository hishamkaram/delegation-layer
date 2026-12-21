"""Every selected release must have a complete, verified receipt."""

import json
from copy import deepcopy
from pathlib import Path
import tempfile
import unittest

from scripts.acceptance.private_cli.scheduler import releases
from scripts.acceptance.private_cli.scheduler.upgrade.evidence import verify_upgrade_output


class UpgradeReceiptTests(unittest.TestCase):
    def receipt(self):
        release = releases.RELEASES[0]
        return {"result": "PASS", "status": "passed", "safe_stage": "scheduler-release-upgrade-proved",
                "cleanup": {"status": "passed", "private_root": {"status": "removed", "verified": True}, "pending_supervisor_count": 0},
                "historical_distribution": {"version": release.version, "source_commit": release.commit,
                    "checksums_sha256": release.checksums_sha256, "verification": "official-pinned-distribution"},
                "scheduler_upgrade": {"baseline": release.version, "candidate": "0.6.1", "from_schema": 1, "to_schema": 2,
                    "explicit_migration": True, "preservation_before_new_runtime": True, "old_host_joined": True, "old_tasks_closed": True,
                    "doctor_before": "migration_required", "doctor_after": "compatible", "doctor_read_only": True,
                    "reliability_state_preserved": True},
                "upgrade_acceptance": {"preserved_definitions": 3, "schema_verified": 2, "future_ticks": 2,
                    "pause_resume": True, "candidate_restart": True, "unobserved_closed_reservation_reconciled": True,
                    "no_replay_or_backfill": True, "provider_entries": 4,
                    "immutable_evidence_after_runtime": True, "history_skip_coverage": True,
                    "candidate_resume_bounds": [2, 60_000_000_002],
                    "future_due_times": [60_000_000_000, 120_000_000_000],
                    "independent_task_ids": [letter * 32 for letter in "abcd"]}}

    def test_exit_zero_requires_every_runtime_partition_and_canonical_cleanup(self):
        with tempfile.TemporaryDirectory() as directory:
            output = Path(directory)
            baseline = output / "0.4.2"
            baseline.mkdir()
            receipt = baseline / "receipt.json"
            good = self.receipt()
            receipt.write_text(json.dumps(good))
            verify_upgrade_output(output, "0.4.2", "0.6.1")
            mutations = (
                ("cleanup", "status", "retained"),
                ("scheduler_upgrade", "old_tasks_closed", False),
                ("scheduler_upgrade", "preservation_before_new_runtime", False),
                ("scheduler_upgrade", "from_schema", 2),
                ("scheduler_upgrade", "doctor_before", "compatible"),
                ("scheduler_upgrade", "doctor_read_only", False),
                ("scheduler_upgrade", "reliability_state_preserved", False),
                ("upgrade_acceptance", "future_ticks", 1),
                ("upgrade_acceptance", "candidate_restart", False),
                ("upgrade_acceptance", "immutable_evidence_after_runtime", False),
                ("upgrade_acceptance", "history_skip_coverage", False),
                ("upgrade_acceptance", "future_due_times", [0, 120_000_000_000]),
                ("upgrade_acceptance", "provider_entries", 5),
                ("upgrade_acceptance", "independent_task_ids", ["a" * 32] * 4),
            )
            for section, key, value in mutations:
                changed = deepcopy(good)
                changed[section][key] = value
                receipt.write_text(json.dumps(changed))
                with self.subTest(key=key), self.assertRaises(RuntimeError):
                    verify_upgrade_output(output, "0.4.2", "0.6.1")
            receipt.write_text(json.dumps(good))
            with self.assertRaisesRegex(RuntimeError, "baseline"):
                verify_upgrade_output(output, "all", "0.6.1")


if __name__ == "__main__":
    unittest.main()
