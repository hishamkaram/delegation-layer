"""Require ownership and cleanup on every driver exit."""

from __future__ import annotations
import json
from pathlib import Path
import tempfile
import unittest
from unittest.mock import patch
import sys
import scripts.acceptance.provider_drivers.claude.cli as gate

repository_root = str(Path(__file__).resolve().parents[5])
if repository_root not in sys.path:
    sys.path.insert(0, repository_root)

from scripts.acceptance.processes import operations as processes_operations
from scripts.acceptance.tasks import operations as tasks_operations
from scripts.acceptance.provider_drivers.claude import constants as claude_constants
from scripts.acceptance.provider_drivers.claude import protocol as claude_protocol
from scripts.acceptance.provider_drivers.claude import runner as claude_runner
from scripts.acceptance.provider_drivers.claude import runtime as claude_runtime
from scripts.acceptance.directories.operations import DirectoryOwner
from scripts.acceptance.provider_drivers.claude.tests.fixtures import SESSION
from scripts.acceptance.provider_drivers.claude.tests.fixtures import init_event
from scripts.acceptance.provider_drivers.claude.tests.fixtures import answer_event
from scripts.acceptance.provider_drivers.claude.tests.fixtures import stream


class ClaudeOracleTests(unittest.TestCase):
    def test_behavioral_success_is_not_published_when_finalization_fails(self):
        for failure in (False, OSError("injected finalization failure")):
            with self.subTest(failure=repr(failure)), \
                    tempfile.TemporaryDirectory(prefix="claude-finalize-unit-") as temporary:
                root = Path(temporary)
                output = root / "evidence"
                output.mkdir()
                owner = object.__new__(gate.ClaudeAcceptance)
                owner.output = output
                owner.state = root / "state"
                owner.workspace = root / "workspace"
                owner.closed = True
                owner.daemon = None
                owner.dispatch_attempts = set()
                owner.tasks = {"fresh": "a" * 32, "resume": "b" * 32}
                owner.records = {}
                for name in ("fresh", "resume"):
                    directory = root / name
                    directory.mkdir()
                    (directory / "outcome.json").write_text("{}")
                    parsed = claude_protocol.parse_claude_events(stream([init_event(), answer_event()]))
                    owner.records[name] = {
                        "reference": {"conversation_id": SESSION},
                        "directory": directory,
                        "outcome": {"evidence_sha256": "c" * 64},
                        "request": {}, "meta": {}, "seal": {}, "payload": None,
                        "parsed": parsed, "init": claude_protocol.validate_init_profile(parsed),
                        "resume_controls": None, "snapshot": {},
                    }
                self.enterContext(patch.object(owner, 'setup', lambda: None))
                self.enterContext(patch.object(owner, 'run_fresh', lambda: owner.records["fresh"]))
                self.enterContext(patch.object(owner, 'run_resume', lambda _fresh: owner.records["resume"]))
                self.enterContext(patch.object(owner, 'replay', lambda: None))
                self.enterContext(patch.object(owner, 'shutdown', lambda: None))
                self.enterContext(patch.object(owner, 'retain_failure_ownership', lambda: True))
                calls = []

                def finalize(success):
                    calls.append(success)
                    if success and isinstance(failure, BaseException):
                        raise failure
                    return not success or failure is not False

                self.enterContext(patch.object(owner, 'finalize', finalize))
                argv = ["--tools", str(root), "--pueue", "/pueue", "--pueued", "/pueued",
                        "--output", str(output)]
                with patch.object(gate, "ClaudeAcceptance", return_value=owner):
                    code = gate.main(argv)

                self.assertEqual(code, 1)
                self.assertEqual(calls, [True, False])
                self.assertFalse((output / "success.json").exists())
                self.assertTrue((output / "failure.json").is_file())
                cleanup = json.loads((output / "failure-cleanup.json").read_text())
                self.assertTrue(cleanup["passed_receipt_absent"])
                self.assertTrue(cleanup["artifact_finalization_completed"])

    def test_failure_diagnostic_write_cannot_skip_retained_cleanup(self):
        with tempfile.TemporaryDirectory() as temporary:
            root = Path(temporary)
            owner = object.__new__(gate.ClaudeAcceptance)
            owner.output = root / "evidence"
            owner.output.mkdir()
            owner.state = root / "state"
            owner.workspace = root / "workspace"
            owner.tasks = {}
            owner.dispatch_attempts = set()
            owner.daemon = None
            owner.closed = False

            def fail_setup():
                raise RuntimeError("primary acceptance failure")

            retained = []
            self.enterContext(patch.object(owner, 'setup', fail_setup))
            self.enterContext(patch.object(owner, 'retain_failure_ownership', lambda: retained.append(True) or True))
            original_write_json = claude_runner.write_json

            def fail_diagnostics(path, *args, **kwargs):
                if Path(path).name == "failure.json":
                    raise OSError("injected diagnostics write failure")
                return original_write_json(path, *args, **kwargs)

            with patch.object(claude_runner, "write_json", side_effect=fail_diagnostics):
                with self.assertRaisesRegex(RuntimeError, "primary acceptance failure"):
                    owner.run()

            self.assertEqual(retained, [True])
            cleanup = json.loads((owner.output / "failure-cleanup.json").read_text())
            self.assertTrue(cleanup["natural_daemon_shutdown"])
            self.assertFalse(cleanup["failure_diagnostics_written"])

    def test_dispatch_registers_complete_expected_binding_before_admission(self):
        class FakeOps(tasks_operations.NativeTaskOps):
            root_id = None

            def __init__(self):
                self.expected = None

            def expect_inspection(self, task_id, binding=None):
                self.expected = task_id, binding

            def dispatch(self, name, task, argv, **_options: object):
                self.dispatched = name, task, argv
                return {"root_id": "a" * 32}

        owner = object.__new__(gate.ClaudeAcceptance)
        owner.root_id = None
        owner.inspection_binding = {
            "definition_revision": claude_constants.RUNTIME_INSPECTION_REVISION,
            "definition_sha256": "a" * 64,
            "helper_executable": "/fixture/claude",
            "helper_sha256": "b" * 64,
            "worker_executable": "/fixture/runner",
            "worker_sha256": "c" * 64,
            "environment": ["HOME=/fixture/home"],
            "supervisor": {"expected": True},
        }
        operations = FakeOps()
        owner.ops = operations
        self.enterContext(patch.object(owner, 'dispatch_arguments', lambda task, brief, predecessor=None: ["delegate", task]))
        binding = owner.inspection_binding
        response = owner.dispatch("fresh", "b" * 32, Path("/fixture/brief"))
        self.assertEqual(response["root_id"], "a" * 32)
        self.assertEqual(operations.expected, ("b" * 32, binding))

    def test_acceptance_receipt_labels_are_neutral(self):
        self.assertEqual(claude_constants.ACCEPTANCE_STATUS, "acceptance-passed")
        self.assertEqual(claude_constants.PRELAUNCH_STATUS, "planned")
        self.assertNotIn("candidate", claude_constants.ACCEPTANCE_STATUS.lower())

    def test_finalize_removes_closed_private_roots_and_raw_process_captures(self):
        with tempfile.TemporaryDirectory() as temporary:
            root = Path(temporary)
            state_parent = root / "states"
            pueue_parent = root / "pueue"
            output = root / "evidence"
            state = state_parent / "claude-run"
            workspace = pueue_parent / "workspace-run"
            pueue = pueue_parent / "claude-pueue"
            state_parent.mkdir()
            pueue_parent.mkdir()
            output.mkdir()
            owner = DirectoryOwner()
            state_token = owner.create("acceptance state", state, state_parent)
            workspace_token = owner.create("acceptance workspace", workspace, pueue_parent)
            raw_token = owner.create("raw process captures", output / "processes", output)
            pueue_token = owner.create("private pueue", pueue, pueue_parent)
            owner = object.__new__(gate.ClaudeAcceptance)
            owner.output = output
            owner.closed = True
            owner.state_parent = state
            owner.workspace_parent = workspace
            owner.owned_directories = (
                state_token, workspace_token, raw_token,
            )
            owner.pueue_base = pueue
            owner.pueue_owned_directories = (pueue_token,)
            owner.processes = processes_operations.Processes.__new__(processes_operations.Processes)
            owner.processes.capture_root = raw_token
            with patch.object(claude_runner, "DEFAULT_STATE_PARENT", state_parent), \
                    patch.object(claude_runtime, "PUEUE_PARENT", pueue_parent):
                self.assertTrue(owner.finalize(True))

            self.assertFalse(state.exists())
            self.assertFalse(workspace.exists())
            self.assertFalse(pueue.exists())
            self.assertFalse((output / "processes").exists())


if __name__ == "__main__":
    unittest.main()
