"""Hook proof combines native lifecycle, actual tool work and independent effects."""

from __future__ import annotations

from argparse import Namespace
from copy import deepcopy
import hashlib
import json
from pathlib import Path
import shutil
import sys
import tempfile
from types import SimpleNamespace
import unittest
from unittest.mock import patch

from scripts.acceptance.evidence.files import digest, read_json, write_json
from scripts.acceptance.evidence.validation import AcceptanceFailure
from scripts.acceptance.native import extensions, hooks, workflow
from scripts.acceptance.native.bindings import ProviderRuntimeBindings
from scripts.acceptance.native.compatibility import hook as hook_helper
from scripts.acceptance.native.compatibility.fixture import FixtureEvent
from scripts.acceptance.native.compatibility.journal import Journal
from scripts.acceptance.native.errors import BlockedFailure
from scripts.acceptance.native.tests.support import configured_words, lifetime_closure_source
from scripts.acceptance.native.tests import extension as extension_fixtures
from scripts.acceptance.testing.record_fixtures import object_at


SESSION, FRESH, RESUME = "native-thread", "a" * 32, "b" * 32


class HookConsumerTests(unittest.TestCase):
    def owner(self, kind="command", phase="pre", result="pass"):
        # Reuse the finite directory fixture without inheriting and rerunning its suite.
        helper = extension_fixtures.ExtensionFixture()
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
            document = tomllib.loads(text)
            value = document["hooks"]["PreToolUse"][0]
            self.assertEqual(value["matcher"], ".*compatibility_write$")
            handler = value["hooks"][0]
            self.assertEqual(handler["onFailure"], "block")
            self.assertEqual(handler["type"], "command" if kind == "command" else "mcp_tool")
            words = configured_words(document, {str(Path(sys.executable)), str(Path(hook_helper.__file__)),
                                                str(owner.extension_fixture.path)})
            for forbidden in ("trust", "bypass"):
                self.assertNotIn(forbidden, "\n".join(words))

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


class HookCollectionTests(unittest.TestCase):
    def case(self) -> tuple[workflow.NativeAcceptance, Path]:
        # Borrow the owned configuration/evidence setup, not its prefilled identity stub.
        helper = HookConsumerTests("test_native_pass_and_pre_post_block_have_independent_effects")
        self.addCleanup(helper.doCleanups)
        prepared = helper.owner(result="fail")
        owner = object.__new__(workflow.NativeAcceptance)
        owner.provider, owner.mode, owner.scenario = prepared.provider, prepared.mode, prepared.scenario
        owner.workspace, owner.extension_fixture = prepared.workspace, prepared.extension_fixture
        owner.args, owner.hook_control = prepared.args, prepared.hook_control
        owner.provider_executable, owner.provider_version = prepared.provider_executable, None
        owner._provider_bindings = ProviderRuntimeBindings()
        owner.root_id, owner.tasks = "f" * 32, {"fresh": FRESH}
        owner.state, owner.output = prepared.base / "state", prepared.base / "output"
        owner.output.mkdir()
        owner.records = {}
        owner.model_discovery_summary = None
        owner.delegate, owner.runner = Path("/installed/delegate"), Path("/installed/delegate-run")
        owner.pueue, owner.pueued = Path("/installed/pueue"), Path("/installed/pueued")
        owner.pueue_version = owner.pueued_version = "fixture-version"
        _audit, native = helper.evidence(owner)
        with Journal(owner.extension_fixture.path, owner.extension_fixture.nonce, "hook") as journal:
            journal.record("started")
            journal.record("hook", phase="pre", outcome="failed")
        with Journal(owner.extension_fixture.path, owner.extension_fixture.nonce, "server") as journal:
            journal.record("started")
            journal.record("probe", tool="compatibility_probe", outcome="passed")
            journal.record("probe", tool="compatibility_probe", outcome="passed")
        directory = owner.state / "tasks" / FRESH
        (directory / "raw").mkdir(parents=True)
        brief = b"controlled negative hook and independent probes\n"
        (directory / "brief.md").write_bytes(brief)
        write_json(directory / "task.json", {
            "root_id": owner.root_id, "task_id": FRESH, "provider": owner.provider,
            "mode": owner.mode, "canonical_cwd": str(owner.workspace),
            "requested_config": {"permission": owner.mode, "budget": "5m0s", "interactive": True},
            "budget_nanos": 300_000_000_000, "brief_length": len(brief),
            "brief_sha256": hashlib.sha256(brief).hexdigest(),
        })
        spec = digest(directory / "task.json")
        write_json(directory / "meta.json", {
            "root_id": owner.root_id, "task_id": FRESH, "spec_sha256": spec,
            "provider_executable": str(owner.provider_executable), "provider_version": "",
            "runtime_preflight_sha256": "e" * 64, "environment_recorded": True,
        })
        bound = {"root_id": owner.root_id, "task_id": FRESH,
                 "spec_sha256": spec, "meta_sha256": digest(directory / "meta.json")}
        write_json(directory / "provider.start", {
            **bound, "schema_version": 1, "budget_nanos": 300_000_000_000,
            "created_at": "2026-12-04T08:00:00Z",
        })
        runtime = {"provider_executable": str(owner.provider_executable), "provider_version": "0.173.0"}
        write_json(directory / "provider.started.json", {
            **bound, **runtime, "schema_version": 1,
            "started_at": "2026-12-04T08:00:00Z", "diagnostic_nanos": 0,
        })
        raw = b"".join((json.dumps(event) + "\n").encode() for event in native)
        (directory / "raw" / "stdout").write_bytes(raw)
        evidence = "c" * 64
        write_json(directory / "provider.exit", {
            **bound, **runtime, "invocation_state": "started", "exit_code": 0, "error": "",
            "manifest_sha256": evidence, "raw_manifest": [{"path": "raw/stdout", "size": len(raw),
                "sha256": hashlib.sha256(raw).hexdigest()}],
        })
        write_json(directory / "provider.ref.json", {"conversation_id": SESSION})
        payload = b"Controlled hook blocked the write; both probes completed.\n"
        (directory / "result.txt").write_bytes(payload)
        descriptor = {"basename": "result.txt", "length": len(payload),
                      "sha256": hashlib.sha256(payload).hexdigest()}
        outcome = {"verdict": "committed", "payload": descriptor, "evidence_sha256": evidence}
        write_json(directory / "outcome.json", outcome)
        response = {"publication": "committed", "outcome": outcome,
                    "payload": descriptor, "evidence_sha256": evidence}
        self.enterContext(patch.object(owner, "ops", SimpleNamespace(root_id=None,
            collect=lambda *_args, **_kwargs: response), create=True))
        return owner, directory

    def test_collection_binds_real_launch_identity_before_the_failed_hook_oracle(self) -> None:
        owner, _directory = self.case()
        self.assertIsNone(owner._provider_bindings.identity_for(FRESH))
        owner.collect("fresh-collect", FRESH)
        observation = object_at(owner.records["fresh-collect"], "extension", "hook")
        self.assertEqual(observation["native_status"], "blocked")
        self.assertEqual(observation["marker"], "absent")
        self.assertEqual(owner._provider_bindings.identity_for(FRESH), {
            "executable": str(owner.provider_executable), "version": "0.173.0"})
        self.assertEqual(read_json(owner.output / "binding.json")["provider_task_id"], FRESH)

    def test_invalid_request_metadata_launch_or_seal_cannot_supply_a_hook_identity(self) -> None:
        for invalid in ("request", "metadata", "launch", "seal"):
            with self.subTest(invalid=invalid):
                owner, directory = self.case()
                if invalid == "request":
                    record = read_json(directory / "task.json")
                    record["canonical_cwd"] = str(owner.workspace.parent)
                    write_json(directory / "task.json", record, replace=True)
                elif invalid == "metadata":
                    record = read_json(directory / "meta.json")
                    record["spec_sha256"] = "d" * 64
                    write_json(directory / "meta.json", record, replace=True)
                else:
                    record = read_json(directory / "provider.exit")
                    record["provider_executable" if invalid == "launch" else "manifest_sha256"] = (
                        "/another/codex" if invalid == "launch" else "d" * 64)
                    write_json(directory / "provider.exit", record, replace=True)
                with self.assertRaises(AcceptanceFailure):
                    owner.collect("fresh-collect", FRESH)
                self.assertIsNone(owner._provider_bindings.identity_for(FRESH))
                self.assertFalse((owner.output / "binding.json").exists())

    def test_recorded_launch_identity_must_still_match_the_passed_hook_control(self) -> None:
        owner, _directory = self.case()
        owner.hook_control = {"sha256": "c" * 64,
            "runtimes": ({"executable": "/another/codex", "version": "0.173.0"},)}
        with self.assertRaisesRegex(AcceptanceFailure, "provider identity"):
            owner.collect("fresh-collect", FRESH)
        self.assertIsNotNone(owner._provider_bindings.identity_for(FRESH))


if __name__ == "__main__":
    unittest.main()
