"""Validate aborted attempts and retry history against closure records."""

from __future__ import annotations
from pathlib import Path
import unittest
import sys

repository_root = str(Path(__file__).resolve().parents[4])
if repository_root not in sys.path:
    sys.path.insert(0, repository_root)

from scripts.acceptance.evidence import digests as evidence_digests
from scripts.acceptance.evidence import encoding as evidence_encoding
from scripts.acceptance.tasks import specification as tasks_specification
from scripts.acceptance.workspaces.admission import evidence as workspaces_admission_evidence
from scripts.acceptance.testing.record_fixtures import object_at
from scripts.acceptance.evidence.validation import AcceptanceFailure
from scripts.acceptance.inspections.binding import _inspection_group
from scripts.acceptance.evidence.files import read_json
from scripts.acceptance.evidence.files import write_json
from scripts.acceptance.inspections.tests.attemptfixture import AttemptFixture
from scripts.acceptance.inspections.tests.attemptfixture import INITIAL_REQUEST
from scripts.acceptance.inspections.tests.attemptfixture import REPLAY_REQUEST
from scripts.acceptance.inspections.tests.attemptfixture import ROOT
from scripts.acceptance.inspections.tests.attemptfixture import TASK


class AttemptHistoryTests(AttemptFixture):
    def test_submission_only_fenced_history_is_valid_but_receipt_only_is_not(self):
        _, directory, ops = self.managed_history()
        self.write_unlaunched_fence(directory, directory.name)
        receipt = (directory / "receipt.json").read_bytes()
        (directory / "receipt.json").unlink()
        journals = ops.validate_inspection_journals(allow_failure=True)
        self.assertTrue(journals[TASK]["historical_aborted"])
        self.assertIsNone(journals[TASK]["receipt"])
        self.assertIsNotNone(journals[TASK]["submission"])
        (directory / "receipt.json").write_bytes(receipt)
        (directory / "submission.json").unlink()
        with self.assertRaisesRegex(AcceptanceFailure, "scheduling records are incomplete"):
            ops.validate_inspection_journals(allow_failure=True)

    def test_repeated_aborted_attempts_without_an_ordinary_task_are_history(self):
        binding = self.inspection_binding()
        directories = []
        for sequence in (1, 2):
            self.write_workspace(sequence=sequence, closure="aborted-not-launched")
            record = self.task_record(reservation=sequence)
            attempt = workspaces_admission_evidence._workspace_admission_attempt(
                self.state, ROOT, record, "aborted admission")
            directory = self.write_inspection(record, attempt["operation_id"], binding)
            self.write_unlaunched_fence(directory, directory.name)
            directories.append(directory)
        ops = self.queue_ops(binding)
        journals = ops.validate_inspection_journals(allow_failure=True)
        selected = journals[TASK]
        self.assertEqual(selected["operation_id"], directories[-1].name)
        self.assertTrue(selected["historical_aborted"])
        self.assertFalse(selected["ordinary_task_present"])
        self.assertEqual(len(selected["historical_attempts"]), 1)
        request = read_json(directories[0] / "request.json")
        object_at(request, "task")["budget_nanos"] = 2
        request["task_sha256"] = evidence_digests.sha(
            tasks_specification._canonical_task_bytes(request["task"]))
        self.replace_request_fixture(directories[0], request)
        self.write_unlaunched_fence(directories[0], directories[0].name)
        with self.assertRaisesRegex(AcceptanceFailure, "differs from aborted admission"):
            ops.validate_inspection_journals(allow_failure=True)

    def test_aborted_admission_preserves_independently_successful_inspection(self):
        _, directory, ops = self.managed_history()
        self.write_helper_result(directory, "eligible")
        journal = ops.validate_inspection_journals(allow_failure=True)[TASK]
        self.assertTrue(journal["historical_aborted"])
        self.assertEqual(object_at(journal, "result")["reason"], "eligible")
        self.assertEqual(object_at(journal, "managed_lifetime", "worker_wait")["result"], "success")

    def test_aborted_admission_preserves_started_helper_without_result(self):
        _, directory, ops = self.managed_history()
        self.write_helper_result(directory, None)
        journal = ops.validate_inspection_journals(allow_failure=True)[TASK]
        self.assertTrue(journal["historical_aborted"])
        self.assertIsNotNone(journal["start"])
        self.assertIsNone(journal["result"])
        self.assertEqual(object_at(journal, "managed_lifetime", "worker_wait")["result"], "exit-error")

    def test_aborted_admission_keeps_eligible_candidate_before_completion_crash(self):
        _, directory, ops = self.managed_history()
        self.write_helper_result(directory, "eligible")
        (directory / "completion.json").unlink()
        path = directory / "lifetime-worker-wait.json"
        wait = read_json(path)
        wait["result"], wait["exit_code"] = "exit-error", 1
        path.write_bytes(evidence_encoding.canonical_go_json(wait))
        journal = ops.validate_inspection_journals(allow_failure=True)[TASK]
        self.assertTrue(journal["historical_aborted"])
        self.assertEqual(object_at(journal, "result")["reason"], "eligible")
        self.assertIsNone(journal["completion"])
        self.assertEqual(object_at(journal, "managed_lifetime", "worker_wait")["result"], "exit-error")

    def test_aborted_admission_keeps_previous_boot_closure_without_native_wait(self):
        _, directory, ops = self.managed_history()
        self.write_helper_result(directory, "eligible")
        (directory / "lifetime-worker-wait.json").unlink()
        path = directory / "lifetime-termination.json"
        termination = read_json(path)
        termination["cause"] = "previous-boot"
        path.write_bytes(evidence_encoding.canonical_go_json(termination))
        journal = ops.validate_inspection_journals(allow_failure=True)[TASK]
        self.assertTrue(journal["historical_aborted"])
        self.assertEqual(object_at(journal, "result")["reason"], "eligible")
        self.assertIsNone(object_at(journal, "managed_lifetime")["worker_wait"])

    def test_completed_scope_without_wait_is_still_invalid_history(self):
        _, directory, ops = self.managed_history()
        self.write_helper_result(directory, "eligible")
        (directory / "lifetime-worker-wait.json").unlink()
        with self.assertRaisesRegex(AcceptanceFailure, "worker Wait is missing"):
            ops.validate_inspection_journals(allow_failure=True)

    def test_saved_serial_runtime_inspection_keeps_its_validated_group(self):
        _, directory, ops = self.managed_history()
        request = read_json(directory / "request.json")
        request["group"] = _inspection_group(ROOT)
        self.replace_request_fixture(directory, request)
        self.write_helper_result(directory, "eligible")
        journal = ops.validate_inspection_journals(allow_failure=True)[TASK]
        self.assertEqual(journal["group"], _inspection_group(ROOT))
        self.assertEqual(journal["group_parallelism"], 1)

    def test_successful_retry_keeps_positive_fenced_history_and_current_queue_proof(self):
        binding = self.inspection_binding()
        old_first = self.task_record(reservation=1, request_sha256=INITIAL_REQUEST)
        old_second = self.task_record(reservation=2, request_sha256=INITIAL_REQUEST)
        current = self.task_record(reservation=3, request_sha256=INITIAL_REQUEST)
        for task in (old_first, old_second, current):
            task["brief_sha256"] = evidence_digests.sha(b"x")
        self.write_workspace(sequence=1, request_sha256=INITIAL_REQUEST,
                             closure="aborted-not-launched")
        self.write_workspace(sequence=2, request_sha256=INITIAL_REQUEST,
                             closure="aborted-not-launched")
        self.write_workspace(sequence=3, request_sha256=INITIAL_REQUEST,
                             closure="operation-completed")
        first_attempt = workspaces_admission_evidence._workspace_admission_attempt(
            self.state, ROOT, old_first, "first historical admission")
        second_attempt = workspaces_admission_evidence._workspace_admission_attempt(
            self.state, ROOT, old_second, "second historical admission")
        current_attempt = workspaces_admission_evidence._workspace_admission_attempt(
            self.state, ROOT, current, "current admission")

        first_directory = self.write_inspection(
            old_first, first_attempt["operation_id"], binding,
            include_scheduling=False)
        self.write_unlaunched_fence(first_directory, first_attempt["operation_id"])
        second_directory = self.write_inspection(
            old_second, second_attempt["operation_id"], binding)
        self.write_unlaunched_fence(second_directory, second_attempt["operation_id"])

        ordinary = self.state / "tasks" / TASK
        ordinary.mkdir(mode=0o700, parents=True)
        (ordinary / "task.json").write_bytes(tasks_specification._canonical_task_bytes(current))
        (ordinary / "brief.md").write_bytes(b"x")
        current_directory = self.write_inspection(
            current, current_attempt["operation_id"], binding)
        current_request_sha = evidence_digests.sha(
            (current_directory / "request.json").read_bytes())
        write_json(current_directory / "start.json", {
            "schema_version": 1, "request_sha256": current_request_sha,
            "created_at": "2026-09-15T00:00:02Z",
        })
        write_json(current_directory / "result.json", {
            "schema_version": 1, "request_sha256": current_request_sha,
            "reason": "eligible", "facts": {"eligible": True},
        })
        result_sha = evidence_digests.sha((current_directory / "result.json").read_bytes())
        write_json(current_directory / "completion.json", {
            "schema_version": 1, "request_sha256": current_request_sha,
            "result_sha256": result_sha,
            "completed_at": "2026-09-15T00:00:02Z",
            "native_exit": "successful-exit",
        })
        write_json(current_directory / "worker-observation.json", {
            "schema_version": 1, "request_sha256": current_request_sha,
            "completion_sha256": evidence_digests.sha(
                (current_directory / "completion.json").read_bytes()),
            "numeric_task_id": 42, "state": "succeeded",
        })

        ops = self.queue_ops(binding)
        journals = ops.validate_inspection_journals(allow_failure=False)
        self.assertEqual(journals[TASK]["operation_id"], current_attempt["operation_id"])
        history = journals[TASK]["historical_attempts"]
        self.assertEqual(
            {entry["operation_id"] for entry in history},
            {first_attempt["operation_id"], second_attempt["operation_id"]})
        self.assertTrue(all(entry["historical_aborted"] for entry in history))
        history_by_id = {entry["operation_id"]: entry for entry in history}
        self.assertIsNone(history_by_id[first_attempt["operation_id"]]["receipt"])
        self.assertIsNotNone(history_by_id[second_attempt["operation_id"]]["receipt"])

        status = self.queue_status(
            ops, include_inspection=True,
            inspection_group=_inspection_group(ROOT),
            inspection_operation=current_attempt["operation_id"])
        ops._validate_queue_membership(status, allow_failure=False)

    def test_accepts_current_and_exact_aborted_history_attempts(self):
        self.write_workspace(sequence=1, request_sha256=INITIAL_REQUEST,
                             closure="aborted-not-launched")
        old_task = self.task_record(reservation=1, request_sha256=INITIAL_REQUEST)
        old_attempt = workspaces_admission_evidence._workspace_admission_attempt(
            self.state, ROOT, old_task, "old admission")

        self.write_workspace(sequence=2, request_sha256=INITIAL_REQUEST,
                             closure="operation-completed")
        current_task = self.task_record(reservation=2, request_sha256=INITIAL_REQUEST)
        current_attempt = workspaces_admission_evidence._workspace_admission_attempt(
            self.state, ROOT, current_task, "current admission")
        self.assertNotEqual(old_attempt["operation_id"], current_attempt["operation_id"])
        self.assertEqual(current_attempt["sequence"], 2)
        accepted = workspaces_admission_evidence._validate_historical_workspace_attempt(
            self.state, old_attempt, current_task, ROOT, "history")
        self.assertEqual(accepted["operation_id"], current_attempt["operation_id"])

        # Give the changed request its own later reservation so the admission
        # resolver itself succeeds; history must then reject the digest and
        # budget drift rather than hiding it behind reservation normalization.
        self.write_workspace(sequence=3, request_sha256=REPLAY_REQUEST,
                             closure="operation-completed")
        changed = self.task_record(
            reservation=3, request_sha256=REPLAY_REQUEST, budget_nanos=2)
        with self.assertRaises(AcceptanceFailure):
            workspaces_admission_evidence._validate_historical_workspace_attempt(
                self.state, old_attempt, changed, ROOT, "history")

    def test_workspace_attempt_rejects_a_malformed_task_identity(self):
        self.write_workspace()
        for invalid in (None, True, "not-a-task-id"):
            record = self.task_record()
            record["task_id"] = invalid
            with self.subTest(task=invalid), self.assertRaisesRegex(
                    AcceptanceFailure, "admission task_id is invalid"):
                workspaces_admission_evidence._workspace_admission_attempt(
                    self.state, ROOT, record, "admission")

    def test_history_rejects_noninteger_sequences_including_booleans(self):
        self.write_workspace(sequence=1, closure="aborted-not-launched")
        original = workspaces_admission_evidence._workspace_admission_attempt(
            self.state, ROOT, self.task_record(reservation=1), "old admission")
        self.write_workspace(sequence=2, closure="operation-completed")
        current = self.task_record(reservation=2)
        for sequence in (None, "1", True):
            invalid: dict[str, object] = dict(original)
            invalid["sequence"] = sequence
            with self.subTest(sequence=sequence), self.assertRaisesRegex(
                    AcceptanceFailure, "old admission attempt sequence is invalid"):
                workspaces_admission_evidence._validate_historical_workspace_attempt(
                    self.state, invalid, current, ROOT, "history")


if __name__ == "__main__":
    unittest.main()
