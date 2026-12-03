"""Hook proof combines native lifecycle, actual tool work and independent effects."""

from __future__ import annotations

from argparse import Namespace
from copy import deepcopy
import json
from pathlib import Path
import shutil
import sys
import tempfile
from types import SimpleNamespace
import unittest
from unittest.mock import patch

from scripts.acceptance.evidence.files import write_json
from scripts.acceptance.evidence.validation import AcceptanceFailure
from scripts.acceptance.native import extensions, hooks, workflow
from scripts.acceptance.native.compatibility.fixture import FixtureEvent
from scripts.acceptance.native.errors import BlockedFailure
from scripts.acceptance.native.tests.support import lifetime_closure_source
from scripts.acceptance.native.tests import test_extensions as extension_fixtures
from scripts.acceptance.testing.record_fixtures import object_at


SESSION, FRESH, RESUME = "native-thread", "a" * 32, "b" * 32


class HookConsumerTests(unittest.TestCase):
    def owner(self, kind="command", phase="pre", result="pass"):
        # Reuse the finite directory fixture without inheriting and rerunning its suite.
        helper = extension_fixtures.ExtensionConsumerTests("test_absent_native_activation_blocks_instead_of_accepting_model_prose")
        self.addCleanup(helper.doCleanups)
        owner = helper.owner(mode="workspace-write")
        owner.scenario = "hooks-interactive"
        owner.args = Namespace(hook_kind=kind, hook_phase=phase, hook_result=result, hook_control=None)
        owner.provider_executable = Path("/installed/codex")
        identity = {"executable": str(owner.provider_executable), "version": "0.173.0"}
        owner._provider_bindings = SimpleNamespace(identity_for=lambda _task: identity)
        owner.tasks = {"fresh": FRESH, "resume": RESUME}
        owner.hook_control = {"sha256": "c" * 64, "runtimes": (identity, identity)} if result == "fail" else None
        return owner

    def evidence(self, owner):
        chosen = hooks.selection(owner.args)
        run = {"id": "hook-run", "sourcePath": str(owner.workspace / ".codex/config.toml"),
               "source": "project", "scope": "turn", "executionMode": "sync", "status": "running",
               "eventName": "preToolUse" if chosen.phase == "pre" else "postToolUse",
               "handlerType": "command" if chosen.kind == "command" else "mcpTool"}
        native = [{"method": "turn/started", "params": {"threadId": SESSION, "turn": {"id": "turn"}}}]
        for method, status in (("hook/started", "running"),
                               ("hook/completed", "completed" if chosen.result == "pass" else "blocked")):
            native.append({"method": method, "params": {"threadId": SESSION, "turnId": "turn",
                           "run": {**run, "status": status}}})
        audit = [FixtureEvent("d" * 32, 123, 1, "hook", "compatibility_hook" if chosen.kind == "mcp" else None,
                              chosen.phase, "passed" if chosen.result == "pass" else "failed")]
        if chosen.result == "pass" or chosen.phase == "post":
            native.append({"method": "item/completed", "params": {"threadId": SESSION, "turnId": "turn",
                "item": {"id": "mcp-write", "type": "mcpToolCall", "server": extensions.SERVER_NAME,
                         "tool": "compatibility_write", "status": "completed",
                         "arguments": {"nonce": owner.extension_fixture.nonce}, "error": None,
                         "result": {"content": [{"type": "text", "text": owner.extension_fixture.nonce}]}}}})
            audit.extend((FixtureEvent("d" * 32, 123, 2, "call", "compatibility_write", None, None),
                          FixtureEvent("d" * 32, 123, 3, "write", "compatibility_write", None, "passed")))
            (owner.extension_fixture.path / "effect.txt").write_bytes((owner.extension_fixture.nonce + "\n").encode())
        # Native MCP probe completions supplement the separate hook lifecycle.
        probe_events = extension_fixtures.native_mcp_events(owner, session=SESSION, writes=0)[1:]
        for event in probe_events:
            object_at(event, "params")["turnId"] = "turn"
        native.extend(probe_events)
        return tuple(audit), native

    def test_native_pass_and_pre_post_block_have_independent_effects(self):
        for kind, phase, result in (("command", "pre", "pass"), ("mcp", "post", "pass"),
                                    ("command", "pre", "fail"), ("mcp", "post", "fail")):
            with self.subTest(kind=kind, phase=phase, result=result):
                owner = self.owner(kind, phase, result)
                audit, native = self.evidence(owner)
                native.append({"method": "future/additive", "params": {"threadId": SESSION,
                    "turnId": "turn", "run": {"sourcePath": str(owner.workspace / ".codex/config.toml")}}})
                observed = hooks.verify(owner, audit, native, SESSION, extensions.SERVER_NAME)
                self.assertEqual(observed["native_status"], "completed" if result == "pass" else "blocked")
                self.assertEqual(observed["marker"], "absent" if (phase, result) == ("pre", "fail") else "created")

    def test_prose_missing_audit_wrong_scope_and_plain_failed_hook_are_not_proof(self):
        owner = self.owner(result="fail")
        audit, native = self.evidence(owner)
        for field, value in (("threadId", "child"), ("turnId", "stale")):
            wrong = deepcopy(native)
            wrong[2]["params"][field] = value
            with self.subTest(field=field), self.assertRaises((AcceptanceFailure, BlockedFailure)):
                hooks.verify(owner, audit, wrong, SESSION, extensions.SERVER_NAME)
        for field, value in (("sourcePath", "/another/config.toml"), ("status", "failed"),
                             ("handlerType", "mcpTool"), ("eventName", "postToolUse")):
            wrong = deepcopy(native)
            wrong[2]["params"]["run"][field] = value
            with self.subTest(field=field), self.assertRaises((AcceptanceFailure, BlockedFailure)):
                hooks.verify(owner, audit, wrong, SESSION, extensions.SERVER_NAME)
        with self.assertRaises(AcceptanceFailure):
            hooks.verify(owner, (), native, SESSION, extensions.SERVER_NAME)

    def test_model_direct_mcp_hook_and_unexecuted_write_are_rejected(self):
        owner = self.owner("mcp", "post", "fail")
        audit, native = self.evidence(owner)
        direct = deepcopy(native)
        write_index = next(index for index, event in enumerate(native) if event["method"] == "item/completed" and
                           object_at(event, "params", "item").get("tool") == "compatibility_write")
        object_at(direct[write_index], "params", "item")["tool"] = "compatibility_hook"
        with self.assertRaisesRegex(AcceptanceFailure, "direct model"):
            hooks.verify(owner, audit, direct, SESSION, extensions.SERVER_NAME)
        with self.assertRaisesRegex(AcceptanceFailure, "independently observed"):
            hooks.verify(owner, audit, native[:write_index] + native[write_index + 1:], SESSION, extensions.SERVER_NAME)
        wrong_runtime = dict(owner.hook_control)
        wrong_runtime["runtimes"] = ({"executable": "/other/codex", "version": "0.173.0"},)
        owner.hook_control = wrong_runtime
        with self.assertRaisesRegex(AcceptanceFailure, "provider identity"):
            hooks.verify(owner, audit, native, SESSION, extensions.SERVER_NAME)

    def test_project_configuration_is_native_and_never_grants_trust(self):
        import tomllib

        for kind in ("command", "mcp"):
            owner = self.owner(kind)
            text = hooks.configuration(owner.extension_fixture, hooks.selection(owner.args),
                                       Path(sys.executable), extensions.SERVER_NAME)
            value = tomllib.loads(text)["hooks"]["PreToolUse"][0]
            self.assertEqual(value["matcher"], ".*compatibility_write$")
            handler = value["hooks"][0]
            self.assertEqual(handler["onFailure"], "block")
            self.assertEqual(handler["type"], "command" if kind == "command" else "mcp_tool")
            self.assertNotIn("trust", text)
            self.assertNotIn("bypass", text)

    def test_missing_control_and_unobservable_exec_block_before_native_launch(self):
        owner = self.owner(result="fail")
        with self.assertRaisesRegex(BlockedFailure, "matching passed"):
            hooks.control(owner)
        with self.assertRaisesRegex(BlockedFailure, "omits hook lifecycle"):
            workflow.NativeAcceptance(Namespace(provider="codex:exec", mode="workspace-write", scenario="hooks",
                hook_kind="command", hook_phase="pre", hook_result="fail"))

    def test_control_requires_matching_published_success_and_canonical_closure(self):
        owner = self.owner(result="fail")
        directory = Path(tempfile.mkdtemp(prefix="native-hook-control-"))
        self.addCleanup(shutil.rmtree, directory)
        identity = owner._provider_bindings.identity_for(FRESH)
        proof = lifetime_closure_source(owner.tasks)
        receipt = {"gate": "acceptance-native", "status": "passed", "natural_daemon_shutdown": True,
            "tasks": owner.tasks, "lifetime_closure": proof,
            "provider_runtime_identities": {FRESH: identity, RESUME: identity},
            "controlled_extensions": {"fresh": {"hook": {"context": hooks.context(owner),
                "selection": {"kind": "command", "phase": "pre", "result": "pass"},
                "native_status": "completed", "marker": "created", "independent_audit": True}}}}
        owner.args.hook_control = str(directory)
        for filename in ("success.json", "success-candidate.json"):
            write_json(directory / filename, receipt)
        self.assertIsNotNone(hooks.control(owner))
        object_at(receipt, "controlled_extensions", "fresh", "hook", "context")["host"] = "different-host"
        for filename in ("success.json", "success-candidate.json"):
            write_json(directory / filename, receipt, replace=True)
        with self.assertRaisesRegex(AcceptanceFailure, "does not match"):
            hooks.control(owner)
        (directory / "success.json").write_text(json.dumps({"status": "passed"}))
        with self.assertRaisesRegex(AcceptanceFailure, "published exact"):
            hooks.control(owner)

    def test_consumer_wiring_observes_hook_before_saving_fresh_checkpoint(self):
        owner = self.owner(result="fail")
        audit, native = self.evidence(owner)
        probes = tuple(FixtureEvent("e" * 32, 123, sequence, "probe", "compatibility_probe", None, "passed")
                       for sequence in (1, 2))
        with patch.object(type(owner.extension_fixture), "observations", return_value=audit + probes):
            observed = extensions.observe(owner, continuation=False, native=native, session=SESSION)
            self.assertEqual(object_at(observed, "hook")["native_status"], "blocked")
        resumed = audit + probes + tuple(FixtureEvent("e" * 32, 123, sequence, "probe", "compatibility_probe", None,
                                                     "passed") for sequence in (3, 4))
        with patch.object(type(owner.extension_fixture), "observations", return_value=resumed):
            self.assertNotIn("hook", extensions.observe(owner, continuation=True, session=SESSION,
                native=extension_fixtures.native_mcp_events(owner, continuation=True, session=SESSION)))


if __name__ == "__main__":
    unittest.main()
