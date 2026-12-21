"""Distinguish actual queue membership from native lifetime evidence."""

from __future__ import annotations
from copy import deepcopy
from pathlib import Path
import shlex
import unittest
import sys

repository_root = str(Path(__file__).resolve().parents[4])
if repository_root not in sys.path:
    sys.path.insert(0, repository_root)

from scripts.acceptance.evidence import digests as evidence_digests
from scripts.acceptance.workspaces.admission import evidence as workspaces_admission_evidence
from scripts.acceptance.inspections.tests.fixtures import FixtureProcesses
from scripts.acceptance.testing.record_fixtures import object_at
from scripts.acceptance.evidence.validation import AcceptanceFailure
from scripts.acceptance.tasks.operations import NativeTaskOps
from scripts.acceptance.inspections.binding import _inspection_group
from scripts.acceptance.inspections.tests.attemptfixture import AttemptFixture
from scripts.acceptance.inspections.tests.attemptfixture import INITIAL_REQUEST
from scripts.acceptance.inspections.tests.attemptfixture import ROOT
from scripts.acceptance.inspections.tests.attemptfixture import TASK


class AdmissionQueueTests(AttemptFixture):
    def test_queue_oracle_uses_effective_id_for_label_and_argv(self):
        operation_id = "2d299e0d7e6f79ed6ea4bfed37314c67"
        ops = NativeTaskOps(
            FixtureProcesses(), self.state_parent / "delegate", self.runner, self.pueue,
            self.state_parent, self.state, self.state_parent)
        ops.bind_supervisor(self.config)
        journal = {
            "task_id": TASK,
            "operation_id": operation_id,
            "label": _inspection_group(ROOT) + "-" + operation_id,
            "group": _inspection_group(ROOT),
            "numeric_task_id": 42,
            "result": {"reason": "eligible"},
        }
        argv = [str(self.runner), "--inspection", "--guardian", "--supervised",
                "--root", str(self.state), operation_id]
        row: dict[str, object] = {
            "id": 42,
            "label": journal["label"],
            "group": journal["group"],
            "original_command": shlex.join(argv),
            "command": shlex.join(argv),
            "path": str(self.state_parent),
            "status": {"Done": {"result": "Success"}},
        }
        ops._validate_inspection_queue_row(row, journal, allow_failure=False)
        wrong_argv = deepcopy(row)
        wrong_argv["command"] = shlex.join(argv[:-1] + [TASK])
        with self.assertRaises(AcceptanceFailure):
            ops._validate_inspection_queue_row(wrong_argv, journal, allow_failure=False)
        wrong_label = deepcopy(row)
        wrong_label["label"] = _inspection_group(ROOT) + "-" + TASK
        with self.assertRaises(AcceptanceFailure):
            ops._validate_inspection_queue_row(wrong_label, journal, allow_failure=False)

    def test_failure_queue_requires_historical_guardian_closure_or_terminal_row(self):
        binding = self.inspection_binding()
        old_task = self.task_record(reservation=1, request_sha256=INITIAL_REQUEST)
        old_task["brief_sha256"] = evidence_digests.sha(b"x")
        self.write_workspace(sequence=1, request_sha256=INITIAL_REQUEST,
                             closure="aborted-not-launched")
        old_attempt = workspaces_admission_evidence._workspace_admission_attempt(
            self.state, ROOT, old_task, "old admission")
        old_directory = self.write_inspection(old_task, old_attempt["operation_id"], binding)

        current_task = self.task_record(reservation=2, request_sha256=INITIAL_REQUEST)
        current_task["brief_sha256"] = evidence_digests.sha(b"x")
        self.write_workspace(sequence=2, request_sha256=INITIAL_REQUEST,
                             closure="operation-completed")
        self.write_durable_ordinary(current_task, binding)
        ops = self.queue_ops(binding)
        status = self.queue_status(ops)

        # The old reservation closure proves only workspace admission abort;
        # it is not an inspection-helper closure. A guardian-unstarted
        # historical journal still needs its terminal queue row.
        self.assertFalse(ops.failure_queue_finished(status))

        self.write_unlaunched_fence(old_directory, old_attempt["operation_id"])

        self.assertTrue(ops.failure_queue_finished(status))

    def test_managed_history_cannot_use_a_terminal_queue_row_as_native_closure(self):
        _, directory, ops = self.managed_history()
        status = self.queue_status(
            ops, include_inspection=True, inspection_group="default",
            inspection_operation=directory.name)
        object_at(status, "tasks", "42")["status"] = {"Done": {"result": {"Failed": 1}}}
        self.assertFalse(ops.failure_queue_finished(status))
        with self.assertRaisesRegex(AcceptanceFailure, "historical inspection closure is absent"):
            ops.validate_inspection_journals(allow_failure=True)


if __name__ == "__main__":
    unittest.main()
