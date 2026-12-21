"""Exercise ordinary and managed admission journals with native path aliases."""

from __future__ import annotations
from copy import deepcopy
from pathlib import Path
import tempfile
import unittest
from unittest.mock import patch
import sys

repository_root = str(Path(__file__).resolve().parents[4])
if repository_root not in sys.path:
    sys.path.insert(0, repository_root)

from scripts.acceptance.evidence import digests as evidence_digests
from scripts.acceptance.supervisor import configuration as supervisor_configuration
from scripts.acceptance.tasks import specification as tasks_specification
from scripts.acceptance.workspaces.admission import evidence as workspaces_admission_evidence
from scripts.acceptance.inspections.tests import fixtures as inspection_fixtures
from scripts.acceptance.inspections.tests.fixtures import FixtureProcesses
from scripts.acceptance.testing.record_fixtures import object_at
from scripts.acceptance.evidence.validation import AcceptanceFailure
from scripts.acceptance.tasks.operations import NativeTaskOps
from scripts.acceptance.evidence.files import read_json
from scripts.acceptance.evidence.files import write_json
from scripts.acceptance.inspections.tests.attemptfixture import AttemptFixture
from scripts.acceptance.inspections.tests.attemptfixture import ROOT
from scripts.acceptance.inspections.tests.attemptfixture import TASK


class AdmissionAttemptOracleTests(AttemptFixture):
    def test_full_journal_accepts_existing_ordinary_workspace_attempt(self):
        self.write_workspace()
        task = self.task_record()
        attempt = workspaces_admission_evidence._workspace_admission_attempt(
            self.state, ROOT, task, "ordinary admission")
        operation_id = attempt["operation_id"]
        ordinary = self.state / "tasks" / TASK
        ordinary.mkdir(mode=0o700, parents=True)
        (ordinary / "task.json").write_bytes(tasks_specification._canonical_task_bytes(task))
        (ordinary / "brief.md").write_bytes(b"x")

        binding: dict[str, object] = {
            "definition_revision": "inspection-v1",
            "definition_sha256": "1" * 64,
            "helper_executable": str(self.base / "helper"),
            "worker_executable": str(self.runner),
            "executable_identity": "installed-path-v1",
            "supervisor": supervisor_configuration.supervisor_binding(
                self.pueue, self.config, self.config.parent,
                evidence_digests.sha(self.config.read_bytes()), "pueue fixture"),
        }
        directory = self.state / "inspections" / operation_id
        directory.mkdir(mode=0o700, parents=True)
        request = self.inspection_request(task, operation_id)
        request["binding"] = binding
        write_json(directory / "request.json", request)
        request_sha = evidence_digests.sha((directory / "request.json").read_bytes())
        write_json(directory / "receipt.json", {
            "schema_version": 1, "request_sha256": request_sha, "numeric_task_id": 42,
        })
        write_json(directory / "submission.json", {
            "schema_version": 1, "request_sha256": request_sha,
            "created_at": "2026-09-15T00:00:01Z",
        })
        write_json(directory / "start.json", {
            "schema_version": 1, "request_sha256": request_sha,
            "created_at": "2026-09-15T00:00:02Z",
        })
        write_json(directory / "result.json", {
            "schema_version": 1, "request_sha256": request_sha,
            "reason": "eligible", "facts": {"eligible": True},
        })
        result_sha = evidence_digests.sha((directory / "result.json").read_bytes())
        write_json(directory / "completion.json", {
            "schema_version": 1, "request_sha256": request_sha,
            "result_sha256": result_sha, "completed_at": "2026-09-15T00:00:02Z",
            "native_exit": "successful-exit",
        })
        write_json(directory / "worker-observation.json", {
            "schema_version": 1, "request_sha256": request_sha,
            "completion_sha256": evidence_digests.sha(
                (directory / "completion.json").read_bytes()),
            "numeric_task_id": 42, "state": "succeeded",
        })

        ops = NativeTaskOps(
            FixtureProcesses(), self.state_parent / "delegate", self.runner, self.pueue,
            self.state_parent, self.state, self.state_parent)
        ops.bind_supervisor(self.config)
        ops.dispatch_attempts = {TASK}
        ops.inspection_attempts = {TASK}
        ops.inspection_bindings = {TASK: binding}
        journals = ops.validate_inspection_journals(allow_failure=False)
        self.assertEqual(journals[TASK]["operation_id"], operation_id)
        self.assertTrue(journals[TASK]["ordinary_task_matches"])

    def test_managed_workspace_journal_accepts_private_default_group_and_zero_parallelism(self):
        private_supervisor = self.state / ".supervisor"
        private_supervisor.mkdir(mode=0o700)
        private_config = private_supervisor / "pueue.yml"
        private_config.write_bytes(b"private config")
        private_config.chmod(0o600)

        task = self.task_record()
        task["brief_sha256"] = evidence_digests.sha(b"x")
        self.write_workspace()
        attempt = workspaces_admission_evidence._workspace_admission_attempt(
            self.state, ROOT, task, "managed workspace admission")
        operation_id = attempt["operation_id"]
        ordinary = self.state / "tasks" / TASK
        ordinary.mkdir(mode=0o700, parents=True)
        (ordinary / "task.json").write_bytes(tasks_specification._canonical_task_bytes(task))
        (ordinary / "brief.md").write_bytes(b"x")

        binding = self.inspection_binding(private_config, concurrent=True)
        directory = self.write_inspection(task, operation_id, binding)
        request = read_json(directory / "request.json")
        request_sha = evidence_digests.sha((directory / "request.json").read_bytes())
        write_json(directory / "start.json", {
            "schema_version": 1, "request_sha256": request_sha,
            "created_at": "2026-09-15T00:00:02Z",
        })
        write_json(directory / "result.json", {
            "schema_version": 1, "request_sha256": request_sha,
            "reason": "eligible", "facts": {"eligible": True},
        })
        result_sha = evidence_digests.sha((directory / "result.json").read_bytes())
        write_json(directory / "completion.json", {
            "schema_version": 1, "request_sha256": request_sha,
            "result_sha256": result_sha,
            "completed_at": "2026-09-15T00:00:02Z",
            "native_exit": "successful-exit",
        })
        inspection_fixtures.InspectionFixture.managed_inspection_lifetime(
            directory, request, request_sha, "eligible")
        self.rewrite_lifetime_identity(directory, operation_id)

        ops = self.queue_ops(binding)
        journals = ops.validate_inspection_journals(allow_failure=False)
        self.assertEqual(journals[TASK]["group"], "default")
        self.assertEqual(journals[TASK]["group_parallelism"], 0)
        self.assertEqual(journals[TASK]["operation_id"], operation_id)

        status = self.queue_status(
            ops, include_inspection=True, inspection_group="default",
            inspection_operation=operation_id)
        ops._validate_queue_membership(status, allow_failure=False)
        wrong_parallelism = deepcopy(status)
        object_at(wrong_parallelism, "groups", "default")["parallel_tasks"] = 1
        with self.assertRaises(AcceptanceFailure):
            ops._validate_queue_membership(wrong_parallelism, allow_failure=False)


class AdmissionAttemptFixturePathTests(unittest.TestCase):
    def test_failed_fixture_setup_releases_the_created_directory(self):
        with tempfile.TemporaryDirectory() as parent:
            probe = AdmissionAttemptOracleTests("test_full_journal_accepts_existing_ordinary_workspace_attempt")
            result = unittest.TestResult()
            with patch.object(tempfile, "tempdir", parent), patch.object(
                    Path, "write_bytes", side_effect=OSError("fixture setup interrupted")):
                probe.run(result)
            self.assertEqual(result.testsRun, 1)
            self.assertEqual(len(result.errors), 1)
            self.assertIn("fixture setup interrupted", result.errors[0][1])
            self.assertFalse(probe.base.exists())

    def test_journals_accept_a_symlinked_temporary_parent(self):
        with tempfile.TemporaryDirectory() as temporary:
            parent = Path(temporary).resolve(strict=True)
            actual = parent / "actual"
            actual.mkdir()
            alias = parent / "alias"
            alias.symlink_to(actual, target_is_directory=True)
            for method in (
                    "test_full_journal_accepts_existing_ordinary_workspace_attempt",
                    "test_managed_workspace_journal_accepts_private_default_group_and_zero_parallelism"):
                with self.subTest(method=method), patch.object(tempfile, "tempdir", str(alias)):
                    result = unittest.TestResult()
                    AdmissionAttemptOracleTests(method).run(result)
                    self.assertEqual(result.errors, [])
                    self.assertEqual(result.failures, [])
                    self.assertEqual(result.testsRun, 1)


if __name__ == "__main__":
    unittest.main()
