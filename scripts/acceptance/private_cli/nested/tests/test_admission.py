"""Check nested CLI options, request authority and dispatch receipts."""

import tempfile
import json
import sys
import unittest
import io
from contextlib import redirect_stderr
from functools import partial
from pathlib import Path
from unittest.mock import patch
from types import SimpleNamespace

from scripts.acceptance.evidence.validation import AcceptanceFailure
from scripts.acceptance.private_cli.fixture.lifetime import FixtureLifetime
from scripts.acceptance.directories.operations import DirectoryOwner
from scripts.acceptance.directories.operations import rollback_owned_directories
from scripts.acceptance.private_cli.nested.fixture import dispatch_worker
from scripts.acceptance.private_cli.nested.case import NestedCase
from scripts.acceptance.private_cli.receipt import AcceptanceReceipt
from scripts.acceptance.private_cli.arguments import parse_arguments


class NestedGuardArgumentTests(unittest.TestCase):
    def parse(self, *extra, scenario="nested-survival"):
        arguments = ["acceptance-private-cli", "--pueue", sys.executable, "--pueued", sys.executable,
                     "--output", "/unused-nested-parser-receipt.json"]
        if scenario is not None:
            arguments.extend(["--scenario", scenario, "--nested-topology", "shared-warm",
                              "--expected-backend", "process-group", "--native-fixture", sys.executable,
                              "--parallel-tasks", "3", "--dispatch-workers", "1", "--runtime-only"])
        with patch.object(sys, "argv", [*arguments, *extra]):
            return parse_arguments()[0]

    def test_only_explicit_false_disables_nested_cpu_admission(self):
        self.assertIs(self.parse("--nested-cpu-guard", "false").nested_cpu_guard, False)
        self.assertIs(self.parse().nested_cpu_guard, True)
        self.assertIs(self.parse("--nested-cpu-guard", "true").nested_cpu_guard, True)

    def test_refusal_scenario_accepts_policy_but_other_scenarios_reject_every_explicit_selection(self):
        self.assertIs(self.parse("--nested-cpu-guard", "false", scenario="nested-refused-leader").nested_cpu_guard, False)
        self.assertIs(self.parse(scenario=None).nested_cpu_guard, True)
        for value, scenario in (("0", "nested-survival"), ("true", None), ("false", None)):
            with self.subTest(value=value, scenario=scenario), redirect_stderr(io.StringIO()):
                with self.assertRaises(SystemExit) as caught:
                    self.parse("--nested-cpu-guard", value, scenario=scenario)
                self.assertEqual(caught.exception.code, 2)


class NestedAdmissionPolicyTests(unittest.TestCase):
    def make_case(self, enabled):
        parent = Path(self.enterContext(tempfile.TemporaryDirectory(prefix="nested-policy-")))
        owner = DirectoryOwner()
        self.addCleanup(lambda: rollback_owned_directories(owner.transfer()))
        base = owner.create("nested policy fixture", parent / "fixture", parent)
        state = owner.create("nested policy state", base.directory / "state", base.directory)
        capture = owner.create("nested policy captures", base.directory / "captures", base.directory)
        workspace = owner.create("nested policy workspace", base.directory / "workspace", base.directory)
        lifetime = FixtureLifetime(ownership=owner, base=base.directory, base_token=base, state_token=state,
                                   capture_token=capture, old_install=base.directory / "installed",
                                   old_libexec=base.directory / "libexec")
        args = SimpleNamespace(nested_topology="other-warm", expected_backend="process-group",
                               native_fixture=Path(sys.executable), nested_cpu_guard=enabled)
        fixture = SimpleNamespace(state=state.directory, workspace=workspace.directory,
                                  waiter_directory=base.directory / "waiters", lease_nonce="policy-case")
        receipt = AcceptanceReceipt(parent / "receipt.json", 3, 1, {})
        return NestedCase(args, lifetime, fixture, parent, receipt)

    def assert_request(self, invoke, owner_path, expected_flags):
        fault = RuntimeError("no task may start in this test")
        with patch(owner_path, side_effect=fault) as command:
            with self.assertRaises(RuntimeError) as caught:
                invoke()
        self.assertIs(caught.exception, fault)
        command.assert_called_once()
        arguments = command.call_args.args[2]
        self.assertEqual([argument for argument in arguments if argument.startswith("--cpu-guard")], expected_flags)
        self.assertFalse(any(argument.startswith("--memory-guard") for argument in arguments))

    def test_parent_and_worker_requests_read_the_same_serialized_policy_before_admission(self):
        for enabled in (True, False):
            with self.subTest(enabled=enabled):
                case = self.make_case(enabled)
                configuration = json.loads((case.controls.directory / "configuration.json").read_text())
                self.assertIs(configuration["cpu_guard"], enabled)
                self.assertEqual(case.lifetime.attempted_task_ids, [])
                case.receipt.write("FAIL", {"status": "not-required"}, RuntimeError("provider-free test"))
                evidence = json.loads(case.receipt.output.read_text())["nested_survival"]
                self.assertEqual(evidence["admission_guards"], {
                    "cpu": "enabled" if enabled else "disabled-by-caller", "memory": "enabled"})
                self.assertEqual(evidence["admission_guard_scope"], "positive-fixture-admissions")
                if enabled:
                    self.assertNotIn("admission_guard_limit", evidence)
                else:
                    self.assertEqual(evidence["admission_guard_limit"],
                                     "CPU admission disabled by caller; host load source and fixture-descendant closure are unproven.")
                flags = [] if enabled else ["--cpu-guard=false"]
                for name, state, task_id in (("warm-a", case.a, "a" * 32), ("warm-b", case.b, "b" * 32),
                                             ("leader", case.a, configuration["leader"])):
                    with self.subTest(parent=name):
                        self.assert_request(partial(case.dispatch, state, task_id, Path(configuration["leader_brief"]), "3m", name),
                                            "scripts.acceptance.private_cli.nested.case.run_json", flags)
                for role in ("w1", "w2"):
                    with self.subTest(worker=role):
                        self.assert_request(partial(dispatch_worker, configuration, None, role),
                                            "scripts.acceptance.private_cli.nested.fixture.run_json", flags)

    def test_worker_requires_present_exact_boolean_before_intent_or_invocation(self):
        case = self.make_case(True)
        configuration = json.loads((case.controls.directory / "configuration.json").read_text())
        for invalid in ({}, {"cpu_guard": None}, {"cpu_guard": 0}, {"cpu_guard": "false"}):
            with self.subTest(invalid=invalid):
                changed = {key: value for key, value in configuration.items() if key != "cpu_guard"}
                changed.update(invalid)
                with patch("scripts.acceptance.private_cli.nested.fixture.run_json") as command:
                    with self.assertRaisesRegex(AcceptanceFailure, "present boolean"):
                        dispatch_worker(changed, None, "w1")
                command.assert_not_called()
                self.assertFalse((case.controls.directory / "w1-intent.json").exists())
                self.assertFalse((case.controls.directory / "w1-control-ended.json").exists())


class NestedAdmissionReceiptTests(unittest.TestCase):
    def setUp(self):
        self.root = Path(self.enterContext(tempfile.TemporaryDirectory()))
        self.task_id = "a" * 32
        self.case = NestedCase.__new__(NestedCase)
        self.case.a = self.root
        self.case.b_ids = []
        self.case.lifetime = FixtureLifetime(old_install=self.root / "installed")
        self.case.fixture = SimpleNamespace(workspace=self.root)
        self.case.responses = {}
        self.case.configuration = {"cpu_guard": True}
        self.case.evidence = {}
        self.case.receipts = self.root
        self.receipt = AcceptanceReceipt(self.root / "receipt.json", 3, 1, {})
        self.case.receipt = self.receipt
        self.receipt.add_details(nested_survival=self.case.evidence)

    def test_failed_admission_keeps_only_public_diagnostics_through_cleanup_failure(self):
        failure = {"code": "resource_pressure", "stage": "resource-admission",
                   "reason_code": "memory", "next_action": "retry_later", "private": "private-secret"}
        public_failure = {key: failure[key] for key in ("code", "stage", "reason_code", "next_action")}
        for record, returned_id in (("not_created", self.task_id), ("unknown", self.task_id),
                                    ("created", "b" * 32), ("created", None)):
            with self.subTest(record=record, returned_id=returned_id):
                self.case.evidence.clear()
                self.case.lifetime.attempted_task_ids.clear()
                response = {"schema_version": 1, "command": "dispatch", "root_id": "c" * 32,
                            "task_id": returned_id, "task_record": record, "admission": "not-admitted",
                            "failure": failure, "error": "private-secret",
                            "raw": {"stdout_tail": "private-secret", "stderr_tail": "private-secret"},
                            "provider": {"session": "private-secret"}}
                with patch.object(NestedCase, "command", return_value=response) as command:
                    with self.assertRaisesRegex(AcceptanceFailure, "never redispatch"):
                        self.case.dispatch(self.root, self.task_id, self.root / "brief", "3m", "leader")
                self.assertEqual(command.call_count, 1)
                self.assertEqual(self.case.lifetime.attempted_task_ids, [self.task_id])
                self.assertEqual(self.case.responses, {})
                self.assertIn("failed_admission", self.case.evidence)
                expected = {key: response[key] for key in
                            ("schema_version", "command", "root_id", "task_id", "task_record", "admission")}
                expected.update(name="leader", requested_task_id=self.task_id, failure=public_failure)
                self.receipt.write("FAIL", {"status": "failed"}, RuntimeError("cleanup failed"))
                receipt_text = self.receipt.output.read_text()
                published = json.loads(receipt_text)
                self.assertEqual(published["nested_survival"]["failed_admission"], expected)
                self.assertEqual(published["failure"]["code"], "cleanup_failed")
                self.assertNotIn("private-secret", receipt_text)

    def test_created_admission_keeps_status_observation_and_no_failure_receipt(self):
        response = {"schema_version": 1, "command": "dispatch", "root_id": "c" * 32,
                    "task_id": self.task_id, "task_record": "created", "admission": "admitted"}
        with patch.object(NestedCase, "command", return_value=response) as command, \
                patch("scripts.acceptance.private_cli.nested.case.observe_created_admission") as observe:
            result = self.case.dispatch(self.root, self.task_id, self.root / "brief", "3m", "leader")
        self.assertEqual(result, response)
        self.assertEqual(command.call_count, 2)
        observe.assert_called_once()
        self.assertNotIn("failed_admission", self.case.evidence)
        self.assertEqual(self.receipt.counts["dispatch_completed_count"], 1)
