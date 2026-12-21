"""Check retained evidence and bounded failure snapshots."""

import hashlib
import json
from pathlib import Path
import tempfile
import unittest
from types import SimpleNamespace
from unittest.mock import patch
import sys

repository_root = str(Path(__file__).resolve().parents[4])
if repository_root not in sys.path:
    sys.path.insert(0, repository_root)

from scripts.acceptance.directories import operations as directories_operations
from scripts.acceptance.native import workflow as gate
from scripts.acceptance.native.constants import FAILURE_DIAGNOSTICS_BYTES
from scripts.acceptance.native.timeouts import TimeoutLeaseOwner
from scripts.acceptance.evidence.files import read_json
from scripts.acceptance.evidence.files import write_json


class FailureSnapshotTests(unittest.TestCase):
    def _failure_operation(self, root: Path) -> tuple[gate.NativeAcceptance, Path, str]:
        operation = object.__new__(gate.NativeAcceptance)
        operation.success_candidate = None
        operation.base_parent = root / "delegation-layer-live"
        operation.base = operation.base_parent / "run"
        operation.output = root / "evidence"
        operation.state = operation.base / "state"
        operation.workspace = operation.base / "workspace"
        operation.briefs = operation.base / "briefs"
        operation.pueue_base = operation.base / "pueue"
        operation.models_state = operation.base / "models-state"
        operation.output.mkdir()
        owner = directories_operations.DirectoryOwner()
        owner.create("acceptance base parent", operation.base_parent, root)
        owner.create("acceptance base", operation.base, operation.base_parent)
        owner.create("acceptance state", operation.state, operation.base)
        owner.create("acceptance workspace", operation.workspace, operation.base)
        owner.create("acceptance briefs", operation.briefs, operation.base)
        owner.create("private pueue", operation.pueue_base, operation.base)
        owner.create("private pueue state", operation.pueue_base / "state", operation.pueue_base)
        owner.create("private pueue runtime", operation.pueue_base / "run", operation.pueue_base)
        owner.create("model discovery state", operation.models_state, operation.base)
        raw_token = owner.create("raw process captures", operation.output / "processes", operation.output)
        operation.owned_directories = owner.transfer()
        self.enterContext(patch.object(operation, "processes", SimpleNamespace(capture_root=raw_token), create=True))
        (operation.state / "tasks").mkdir()
        operation.closed = True
        operation.provider = "pi:json"
        operation.mode = "workspace-write"
        operation.scenario = "write"
        operation.root_id = "a" * 32
        task_id = "b" * 32
        operation.tasks = {"fresh": task_id}
        operation.numeric_ids = {task_id: 7}
        operation.model_discovery_task_id = None
        task = operation.state / "tasks" / task_id
        task.mkdir()
        write_json(operation.output / "failure.json", {
            "gate": "acceptance-native", "status": "failed", "provider": operation.provider,
            "mode": operation.mode, "scenario": operation.scenario, "task_budget": "5m",
            "requested_model": None, "requested_effort": None, "discover_models": False,
            "no_retry": True, "credentials_in_receipt": False,
            "error": "write task did not leave the exact edited target",
            "traceback": "RAW TRACEBACK MUST NOT APPEAR",
        })
        write_json(task / "outcome.json", {
            "verdict": "committed", "predicate": {"adapter": "pi:json", "mode": operation.mode,
                                                        "version": "v1", "sha256": "c" * 64},
            "payload": {"basename": "result.txt", "length": 18, "sha256": "d" * 64},
            "evidence_sha256": "e" * 64,
        })
        write_json(task / "provider.exit", {
            "invocation_state": "started", "exit_code": 0,
            "error": "RAW PROVIDER OUTPUT MUST NOT APPEAR",
            "raw_manifest": [{"path": "raw/stdout", "bytes": 44, "sha256": "f" * 64}],
            "manifest_sha256": "1" * 64,
        })
        (task / "result.txt").write_text("RAW RESULT TEXT MUST NOT APPEAR")
        (operation.workspace / "acceptance-write-target.txt").write_text("edited:fixture")
        (operation.output / "processes" / "001-provider").mkdir()
        (operation.output / "processes" / "001-provider" / "stdout").write_text(
            "RAW PROCESS CAPTURE MUST NOT APPEAR")
        return operation, task, task_id

    def test_failure_snapshot_retains_state_and_cleans_process_captures(self):
        # Pinned relocated name: a genuine failure now retains every owned source and raw capture.
        with tempfile.TemporaryDirectory(prefix="native-diagnostic-unit-") as directory:
            operation, _task, task_id = self._failure_operation(Path(directory))

            self.assertTrue(operation.finalize(False))

            snapshot = operation.output / "failure-diagnostics.json"
            data = snapshot.read_bytes()
            self.assertLessEqual(len(data), FAILURE_DIAGNOSTICS_BYTES)
            value = json.loads(data)
            self.assertEqual(value["provider"], "pi:json")
            self.assertEqual(value["mode"], "workspace-write")
            self.assertEqual(value["scenario"], "write")
            self.assertEqual(value["task_ids"], [task_id])
            self.assertEqual(value["status"]["partial"], False)
            self.assertNotIn("RAW", data.decode())
            self.assertTrue(operation.base.exists())
            self.assertTrue(operation.base_parent.exists())
            self.assertTrue(operation.state.exists())
            self.assertTrue(operation.workspace.exists())
            self.assertTrue(operation.briefs.exists())
            self.assertTrue(operation.pueue_base.exists())
            self.assertTrue(operation.models_state.exists())
            self.assertTrue((operation.output / "processes").is_dir())
            receipt = read_json(operation.output / "cleanup.json")
            self.assertEqual(receipt["raw_process_captures"], "retained")
            self.assertEqual(sorted(receipt["retained"]),
                             sorted(owned.label for owned in operation.owned_directories))

            self.assertFalse(operation.finalize(False))
            self.assertEqual(snapshot.read_bytes(), data)

    def test_failure_snapshot_preserves_sanitized_rejection_and_payload_descriptor(self):
        with tempfile.TemporaryDirectory(prefix="native-diagnostic-rejected-unit-") as directory:
            operation, task, task_id = self._failure_operation(Path(directory))
            refusal = b"UNRESTRICTED_REFUSAL_PAYLOAD"
            write_json(task / "outcome.json", {
                "verdict": "rejected",
                "payload": {
                    "basename": "publish.reject", "length": len(refusal),
                    "sha256": hashlib.sha256(refusal).hexdigest(),
                },
                "evidence_sha256": "e" * 64,
                "diagnostics": [{
                    "code": "incomplete_output", "field": "result.text",
                    "message": "provider output did not contain a complete answer",
                    "raw": "MUST NOT APPEAR",
                }],
            }, replace=True)
            (task / "publish.reject").write_bytes(refusal)

            self.assertTrue(operation.finalize(False))

            value = read_json(operation.output / "failure-diagnostics.json")
            diagnostic_task = next(item for item in value["tasks"] if item["task_id"] == task_id)
            self.assertEqual(diagnostic_task["outcome"]["diagnostics"], [{
                "code": "incomplete_output", "field": "result.text",
                "message": "provider output did not contain a complete answer",
            }])
            descriptor = diagnostic_task["files"]["publish.reject"]
            self.assertEqual(descriptor["bytes"], len(refusal))
            self.assertEqual(descriptor["sha256"], hashlib.sha256(refusal).hexdigest())
            snapshot = (operation.output / "failure-diagnostics.json").read_text()
            self.assertNotIn("UNRESTRICTED_REFUSAL_PAYLOAD", snapshot)
            self.assertNotIn("MUST NOT APPEAR", snapshot)
            self.assertTrue(operation.base.exists())
            self.assertTrue((operation.output / "processes").is_dir())

    def test_failure_snapshot_is_bounded_and_marks_truncation(self):
        with tempfile.TemporaryDirectory(prefix="native-diagnostic-bound-unit-") as directory:
            operation, _task, _task_id = self._failure_operation(Path(directory))
            write_json(_task / "provider.exit", {
                "invocation_state": "started", "exit_code": 1,
                "raw_manifest": [
                    {"path": "raw/" + ("m" * 220), "bytes": index, "sha256": "f" * 64}
                    for index in range(3000)
                ],
            }, replace=True)
            for index in range(1500):
                name = f"{index:04d}-" + ("x" * 230)
                (operation.workspace / name).write_bytes(b"workspace metadata only")

            self.assertTrue(operation.finalize(False))

            snapshot = operation.output / "failure-diagnostics.json"
            self.assertLessEqual(snapshot.stat().st_size, FAILURE_DIAGNOSTICS_BYTES)
            value = read_json(snapshot)
            self.assertTrue(value["status"]["partial"])
            self.assertTrue(value["status"]["truncated"])
            self.assertTrue(operation.base.exists())
            self.assertTrue((operation.output / "processes").is_dir())

    def test_failure_snapshot_error_retains_state_and_raw_captures(self):
        with tempfile.TemporaryDirectory(prefix="native-diagnostic-failure-unit-") as directory:
            operation, _task, _task_id = self._failure_operation(Path(directory))
            with patch.object(operation, "_failure_diagnostics",
                              side_effect=OSError("injected snapshot failure")):
                self.assertTrue(operation.finalize(False))

            self.assertTrue(operation.base.exists())
            self.assertTrue((operation.output / "processes").is_dir())
            self.assertFalse((operation.output / "failure-diagnostics.json").exists())
            receipt = read_json(operation.output / "cleanup.json")
            self.assertEqual(receipt["raw_process_captures"], "retained")

    def test_blocked_snapshot_error_retains_raw_captures_after_state_cleanup(self):
        with tempfile.TemporaryDirectory(prefix="native-blocked-diagnostic-failure-unit-") as directory:
            operation, _task, _task_id = self._failure_operation(Path(directory))
            with patch.object(operation, "_failure_diagnostics",
                              side_effect=OSError("injected snapshot failure")):
                self.assertTrue(operation.finalize(False, blocked=True))

            self.assertFalse(operation.base.exists())
            self.assertTrue((operation.output / "processes").is_dir())
            self.assertFalse((operation.output / "failure-diagnostics.json").exists())
            receipt = read_json(operation.output / "cleanup.json")
            self.assertEqual(receipt["raw_process_captures"], "retained")

    def test_blocked_cleanup_removes_closed_state_and_raw_captures(self):
        with tempfile.TemporaryDirectory(prefix="native-blocked-cleanup-unit-") as directory:
            operation, _task, _task_id = self._failure_operation(Path(directory))

            self.assertTrue(operation.finalize(False, blocked=True))

            self.assertFalse(operation.base.exists())
            self.assertFalse(operation.output.joinpath("processes").exists())
            receipt = read_json(operation.output / "cleanup.json")
            self.assertEqual(receipt["status"], "removed")
            self.assertEqual(receipt["raw_process_captures"], "removed")

    def test_uncertain_operator_preparation_retains_owned_inputs_on_block(self):
        with tempfile.TemporaryDirectory(prefix="native-preparation-retain-unit-") as directory:
            operation, _task, _task_id = self._failure_operation(Path(directory))
            operation.native_preparation_unresolved = True
            operation.timeout_state = TimeoutLeaseOwner(
                operation.workspace, False, directories_operations.DirectoryOwner())
            operator_file = operation.timeout_state.marker_file
            operator_file.write_bytes(b"operator preparation input must be retained\n")

            self.assertTrue(operation.finalize(False, blocked=True))

            self.assertTrue(operation.base.exists())
            self.assertEqual(operator_file.read_bytes(), b"operator preparation input must be retained\n")
            self.assertTrue((operation.output / "processes").is_dir())
            receipt = read_json(operation.output / "cleanup.json")
            self.assertEqual(set(receipt["retained"]), {entry.label for entry in operation.owned_directories})
            self.assertEqual(receipt["raw_process_captures"], "retained")
