"""Check inspection and admission identities against reservation history."""

from __future__ import annotations
from copy import deepcopy
from pathlib import Path
import unittest
from unittest.mock import patch
import sys

repository_root = str(Path(__file__).resolve().parents[4])
if repository_root not in sys.path:
    sys.path.insert(0, repository_root)

from scripts.acceptance.evidence import encoding as evidence_encoding
from scripts.acceptance.workspaces.admission import evidence as workspaces_admission_evidence
from scripts.acceptance.inspections.tests.fixtures import FixtureProcesses
from scripts.acceptance.testing.record_fixtures import object_at
from scripts.acceptance.evidence.validation import AcceptanceFailure
from scripts.acceptance.tasks.operations import NativeTaskOps
from scripts.acceptance.evidence.files import write_json
from scripts.acceptance.inspections.tests.attemptfixture import AttemptFixture
from scripts.acceptance.inspections.tests.attemptfixture import INITIAL_REQUEST
from scripts.acceptance.inspections.tests.attemptfixture import REPLAY_REQUEST
from scripts.acceptance.inspections.tests.attemptfixture import ROOT
from scripts.acceptance.inspections.tests.attemptfixture import TASK
from scripts.acceptance.inspections.tests.attemptfixture import WORKSPACE


class ReservationTests(AttemptFixture):
    def test_inspection_binding_observes_installed_paths_without_program_reads(self):
        original_read = Path.read_bytes

        def read_data(path):
            self.assertNotIn(path, (self.runner, self.pueue),
                             "installed executable contents were read")
            return original_read(path)

        with patch.object(Path, "read_bytes", read_data):
            binding = self.inspection_binding()
        self.assertEqual(binding["executable_identity"], "installed-path-v1")
        self.assertNotIn("worker_sha256", binding)
        self.assertNotIn("helper_sha256", binding)

    def test_derived_id_matches_canonical_projection_and_rejects_wrong_id(self):
        self.write_workspace()
        task = self.task_record()
        attempt = workspaces_admission_evidence._workspace_admission_attempt(
            self.state, ROOT, task, "ordinary admission")
        self.assertEqual(attempt["operation_id"], "2d299e0d7e6f79ed6ea4bfed37314c67")
        request = self.inspection_request(task, attempt["operation_id"])
        identity = workspaces_admission_evidence._inspection_request_identity(
            self.state, ROOT, request, attempt["operation_id"], "inspection request")
        self.assertEqual(identity["task_id"], TASK)
        wrong = deepcopy(request)
        wrong["operation_id"] = "1" * 32
        with self.assertRaises(AcceptanceFailure):
            workspaces_admission_evidence._inspection_request_identity(
                self.state, ROOT, wrong, wrong["operation_id"], "inspection request")

    def test_unknown_logical_task_is_not_an_attempt(self):
        other = "1" * 32
        directory = self.state / "inspections" / other
        directory.mkdir(mode=0o700, parents=True)
        task = deepcopy(self.task_record())
        task["task_id"] = other
        task.pop("workspace")
        request = self.inspection_request(task, None)
        request["task_id"] = other
        write_json(directory / "request.json", request)
        ops = NativeTaskOps(
            FixtureProcesses(), self.state_parent / "delegate", self.runner, self.pueue,
            self.state_parent, self.state, self.state_parent)
        ops.dispatch_attempts = {TASK}
        with self.assertRaisesRegex(AcceptanceFailure, "unattempted task"):
            ops._inspection_journal_paths()

    def test_conflicting_reservation_sequence_workspace_and_request_are_rejected(self):
        cases = (
            ("reservation subject", {"reservation": 1}),
            ("sequence", {"reservation": 2}),
            ("workspace", {"workspace": "1" * 32}),
            ("request digest", {"request_sha256": REPLAY_REQUEST}),
        )
        for name, changes in cases:
            with self.subTest(name=name):
                self.write_workspace()
                task = self.task_record()
                if name == "reservation subject":
                    self.write_workspace(reservation_subject={
                        "kind": "admission", "id": TASK, "sha256": REPLAY_REQUEST,
                    })
                else:
                    binding = object_at(task, "workspace")
                    self.assertIsInstance(binding, dict)
                    binding = deepcopy(binding)
                    binding.update(changes)
                    task["workspace"] = binding
                with self.assertRaises(AcceptanceFailure):
                    workspaces_admission_evidence._workspace_admission_attempt(
                        self.state, ROOT, task, f"conflicting {name}")

    def test_stored_reservation_and_closure_sequences_require_canonical_uint64_ints(self):
        for malformed in (True, 1.0):
            with self.subTest(record="reservation", value=malformed):
                self.write_workspace()
                reservation_path = (
                    self.state / "workspaces" / WORKSPACE / "use-00000000000000000001.json")
                reservation = {
                    "schema_version": 1,
                    "workspace_id": WORKSPACE,
                    "sequence": malformed,
                    "subject": {"kind": "admission", "id": TASK, "sha256": INITIAL_REQUEST},
                }
                reservation_path.write_bytes(evidence_encoding.canonical_go_json(reservation))
                with self.assertRaises(AcceptanceFailure):
                    workspaces_admission_evidence._workspace_admission_attempt(
                        self.state, ROOT, self.task_record(), "malformed reservation")

            with self.subTest(record="closure", value=malformed):
                self.write_workspace(closure="aborted-not-launched")
                closure_path = (
                    self.state / "workspaces" / WORKSPACE /
                    "use-00000000000000000001-closed.json")
                closure = {
                    "schema_version": 1,
                    "workspace_id": WORKSPACE,
                    "sequence": malformed,
                    "disposition": "aborted-not-launched",
                }
                closure_path.write_bytes(evidence_encoding.canonical_go_json(closure))
                with self.assertRaises(AcceptanceFailure):
                    workspaces_admission_evidence._workspace_admission_attempt(
                        self.state, ROOT, self.task_record(), "malformed closure")


if __name__ == "__main__":
    unittest.main()
