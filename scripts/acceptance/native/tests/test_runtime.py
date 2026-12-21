"""Require a create-once runtime binding receipt."""

from pathlib import Path
import tempfile
import unittest
import sys

repository_root = str(Path(__file__).resolve().parents[4])
if repository_root not in sys.path:
    sys.path.insert(0, repository_root)

from scripts.acceptance.native import workflow as gate
from scripts.acceptance.evidence.validation import AcceptanceFailure
from scripts.acceptance.native.constants import CANONICAL_TASK_BUDGET
from scripts.acceptance.native.constants import TASK_BUDGET
from scripts.acceptance.evidence.files import read_json


class RuntimeBindingTests(unittest.TestCase):
    def test_runtime_binding_receipt_is_create_once(self):
        with tempfile.TemporaryDirectory(prefix="native-binding-unit-") as directory:
            root = Path(directory)
            output = root / "output"
            output.mkdir()
            files = {}
            for name in ("provider", "delegate", "runner", "pueue", "pueued"):
                path = root / name
                path.write_text(name + "\n")
                files[name] = path

            operation = object.__new__(gate.NativeAcceptance)
            operation.output = output
            operation.provider = "pi:json"
            operation.mode = "read-only"
            operation.scenario = "read-only"
            operation.provider_executable = files["provider"]
            operation.provider_version = "pi-runtime-v1"
            first_task = "a" * 32
            first_identity = {
                "executable": str(files["provider"]),
                "version": operation.provider_version,
                "sha256": "a" * 64,
            }
            operation.delegate = files["delegate"]
            operation.runner = files["runner"]
            operation.pueue = files["pueue"]
            operation.pueued = files["pueued"]
            operation.pueue_version = "pueue 4.0.4"
            operation.pueued_version = "pueued 4.0.4"
            operation._record_provider_runtime_identity(first_task, {
                "provider_executable": first_identity["executable"],
                "provider_version": first_identity["version"],
                "effective_config": {"policy": {
                    "runtime_sha256": first_identity["sha256"],
                }},
            })
            operation.write_binding(first_task, first_identity)
            receipt = read_json(output / "binding.json")
            self.assertEqual(receipt["task_budget"], TASK_BUDGET)
            self.assertEqual(receipt["canonical_task_budget"], CANONICAL_TASK_BUDGET)
            self.assertIsNone(receipt["requested_model"])
            self.assertIsNone(receipt["requested_effort"])
            self.assertIsNone(receipt["model_discovery"])
            self.assertIsNone(receipt["native_mode"])
            self.assertEqual(receipt["provider_identity_scope"], "first-admitted-task")
            self.assertEqual(receipt["provider_task_id"], first_task)
            self.assertNotIn("provider_sha256", receipt)
            self.assertEqual(receipt["schema_version"], 2)
            self.assertEqual(receipt["installed_executables"]["delegate"], str(files["delegate"].resolve()))
            original = (output / "binding.json").read_bytes()

            second_task = "b" * 32
            second_identity = {
                "executable": str(files["provider"]),
                "version": "pi-runtime-v2",
                "sha256": "b" * 64,
            }
            operation._record_provider_runtime_identity(second_task, {
                "provider_executable": second_identity["executable"],
                "provider_version": second_identity["version"],
                "effective_config": {"policy": {
                    "runtime_sha256": second_identity["sha256"],
                }},
            })
            operation.tasks = {"fresh": first_task, "resume": second_task}
            runtime_receipt = operation.provider_runtime_receipt()
            self.assertEqual(runtime_receipt["provider_versions"], {
                first_task: "pi-runtime-v1", second_task: "pi-runtime-v2",
            })
            self.assertEqual(runtime_receipt["provider_runtime_identities"], {
                first_task: first_identity, second_task: second_identity,
            })
            with self.assertRaises(AcceptanceFailure):
                operation.write_binding(second_task, second_identity)
            self.assertEqual((output / "binding.json").read_bytes(), original)
