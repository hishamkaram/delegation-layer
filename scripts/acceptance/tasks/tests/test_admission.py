"""Admission receipt failure retains dispatch authority in the original ledger."""

import unittest
from unittest.mock import Mock, patch

from scripts.acceptance.tasks import operations as tasks
from scripts.acceptance.tasks.contracts import TaskProcesses
from scripts.acceptance.testing.ownership import OwnershipFixture


class TaskOwnerTests(OwnershipFixture):
    def test_admission_receipt_failure_keeps_the_original_ledger_authority(self):
        task = "a" * 32
        root_id = "b" * 32
        operation = tasks.NativeTaskOps(
            Mock(spec=TaskProcesses, run=Mock(side_effect=AssertionError("unexpected task launch")),
                 drain=Mock(side_effect=AssertionError("unexpected process drain"))), self.root / "delegate", self.root / "runner", self.root / "pueue",
            self.root, self.root / "state", self.root)
        operation.dispatch_attempts.add(task)
        response: dict[str, object] = {
            "admission": "admitted", "task_id": task, "root_id": root_id,
            "supervisor": {"matched": True, "numeric_task_id": 7},
        }
        with patch.object(tasks, "write_json", side_effect=OSError("receipt disk full")):
            with self.assertRaisesRegex(OSError, "receipt disk full"):
                operation.record_admission("fresh", task, response)
        self.assertEqual(operation.tasks, {"fresh": task})
        self.assertEqual(operation.numbers, {"fresh": 7})
        self.assertEqual(operation.labels, {"fresh": f"delegate:{root_id}:{task}"})
        self.assertEqual(operation.expected_results, {"fresh": "Success"})
        self.assertEqual(operation.dispatch_attempts, {task})


if __name__ == "__main__":
    unittest.main()
