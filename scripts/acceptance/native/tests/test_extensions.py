"""The native runner consumes actual extension fixture inputs and independent evidence."""

from __future__ import annotations

from argparse import Namespace
from copy import deepcopy
from io import BytesIO
import json
from pathlib import Path
import tempfile
from types import SimpleNamespace
import unittest
from unittest.mock import Mock, patch

from scripts.acceptance.directories.operations import DirectoryOwner
from scripts.acceptance.evidence.validation import AcceptanceFailure
from scripts.acceptance.native import cli, discovery, extensions, hooks, operations, preparation, workflow
from scripts.acceptance.native.compatibility.fixture import FixtureEvent
from scripts.acceptance.native.compatibility.journal import Journal
from scripts.acceptance.native.compatibility.server import Protocol, serve
from scripts.acceptance.native.errors import BlockedFailure
from scripts.acceptance.testing.record_fixtures import object_at


SESSION = "11111111-1111-4111-8111-111111111111"


def native_mcp_events(owner, *, continuation=False, session=SESSION, probes=2, writes=None, tool_calls=None):
    """Version-grounded native tool events, independent of the fixture journals."""
    interactive = owner.scenario in {"mcp-interactive", "hooks-interactive"}
    failure = getattr(owner.args, "mcp_behavior", None) == "initialize-failure"
    if writes is None:
        blocked_pre = (owner.scenario == "hooks-interactive" and owner.args.hook_phase == "pre" and
                       owner.args.hook_result == "fail")
        writes = int(owner.mode == "workspace-write" and not continuation and not blocked_pre)
    tools = ([] if failure else [("compatibility_probe", True)] * probes +
             [("compatibility_write", True)] * writes) if tool_calls is None else tool_calls
    if owner.provider == "claude:print":
        events = [{"type": "system", "subtype": "init", "session_id": session,
                   "mcp_servers": [{"name": extensions.SERVER_NAME, "status": "failed" if failure else "connected"}]}]
        for index, (tool, completed) in enumerate(tools):
            events.extend((
                {"type": "assistant", "session_id": session, "message": {"content": [{"type": "tool_use",
                    "id": f"tool-{index}", "name": f"mcp__{extensions.SERVER_NAME}__{tool}",
                    "input": {"nonce": owner.extension_fixture.nonce}}]}},
                {"type": "user", "session_id": session, "message": {"content": [{"type": "tool_result",
                    "tool_use_id": f"tool-{index}", "is_error": not completed, "content": owner.extension_fixture.nonce}]}}))
        return events
    events = ([{"method": "turn/started", "params": {"threadId": session, "turn": {"id": "turn-1"}}}]
              if interactive else [{"type": "thread.started", "thread_id": session}, {"type": "turn.started"}])
    if failure and interactive:
        events.append({"method": "mcpServer/startupStatus/updated", "params": {"threadId": session,
            "name": extensions.SERVER_NAME, "status": "failed", "error": "controlled initialize failure"}})
    for index, (tool, completed) in enumerate(tools):
        item = {"id": f"tool-{index}", "type": "mcpToolCall" if interactive else "mcp_tool_call",
                "server": extensions.SERVER_NAME, "tool": tool, "arguments": {"nonce": owner.extension_fixture.nonce},
                "status": "completed" if completed else "failed",
                "error": None if completed else {"message": "controlled transport disconnected"},
                "result": {"content": [{"type": "text", "text": owner.extension_fixture.nonce}]} if completed else None}
        events.append({"method": "item/completed", "params": {"threadId": session, "turnId": "turn-1", "item": item}}
                      if interactive else {"type": "item.completed", "item": item})
    return events


class ExtensionConsumerTests(unittest.TestCase):
    def owner(self, provider="codex:exec", *, mode="read-only", behavior="normal"):
        temporary = tempfile.TemporaryDirectory(prefix="native-extension-unit-")
        self.addCleanup(temporary.cleanup)
        root = Path(temporary.name).resolve()
        ownership = DirectoryOwner()
        self.addCleanup(ownership.rollback)
        workspace = ownership.create("unit workspace", root / "workspace", root)
        owner = SimpleNamespace(provider=provider, mode=mode, scenario="mcp",
            workspace=workspace.directory, base=root, _constructor_ownership=ownership,
            args=Namespace(mcp_era="legacy", mcp_behavior=behavior), briefs=root,
            workspace_marker=workspace.directory / "marker.txt")
        owner.extension_fixture = extensions.prepare(owner)
        return owner

    def event(self, event, *, tool=None, outcome=None, sequence=1, instance="a" * 32):
        return FixtureEvent(instance, 123, sequence, event, tool, None, outcome)

    def observe(self, owner, *, continuation=False):
        return extensions.observe(owner, continuation=continuation,
            native=native_mcp_events(owner, continuation=continuation), session=SESSION)

    def exchange(self, owner, tools):
        """Use the real fixture edge and journal without invoking any provider."""
        fixture = owner.extension_fixture
        frames = [{"jsonrpc": "2.0", "id": 1, "method": "initialize", "params": {
            "protocolVersion": "2025-11-25", "capabilities": {},
            "clientInfo": {"name": "consumer-contract", "version": "1"}}}]
        frames.extend({"jsonrpc": "2.0", "id": index, "method": "tools/call",
                       "params": {"name": tool, "arguments": {"nonce": fixture.nonce}}}
                      for index, tool in enumerate(tools, 2))
        source = BytesIO(b"".join((json.dumps(frame) + "\n").encode() for frame in frames))
        output = BytesIO()
        with Journal(fixture.path, fixture.nonce, "server") as journal:
            code = serve(source, output, Protocol(fixture.nonce, "legacy", owner.args.mcp_behavior), journal)
        self.assertEqual(code, 0)
        return [json.loads(line) for line in output.getvalue().splitlines()]

    def test_native_reconnect_preserves_a_failed_write_without_replaying_it(self):
        for provider, scenario in (("claude:print", "mcp"), ("codex:exec", "mcp"),
                                    ("codex:exec", "mcp-interactive")):
            for cut_tool in ("compatibility_write", "compatibility_probe"):
                with self.subTest(provider=provider, scenario=scenario, cut_tool=cut_tool):
                    owner = self.owner(provider, mode="workspace-write", behavior="disconnect-once")
                    owner.scenario = scenario
                    self.exchange(owner, [cut_tool])
                    self.exchange(owner, ["compatibility_probe", "compatibility_probe"])
                    # A parallel write may already be sent but unread when the probe cuts stdio.
                    calls = ([] if cut_tool == "compatibility_write" else [(cut_tool, False)]) + [
                        ("compatibility_write", False), ("compatibility_probe", True), ("compatibility_probe", True)]
                    observed = extensions.observe(owner, continuation=False,
                        native=native_mcp_events(owner, tool_calls=calls), session=SESSION)
                    self.assertEqual(object_at(observed, "native"), {"successful_probes": 2, "write_attempts": 1})
                    self.assertEqual(object_at(observed, "interruption"), {
                        "tool": cut_tool, "write_outcome": "failed-before-effect", "mutation_replayed": False})
                    self.assertIsNone(owner.extension_fixture.marker_bytes())
                    self.exchange(owner, ["compatibility_probe", "compatibility_probe"])
                    resumed = self.observe(owner, continuation=True)
                    self.assertEqual(object_at(resumed, "native")["write_attempts"], 0)
                    self.assertEqual(object_at(resumed, "interruption")["write_outcome"], "failed-before-effect")

    def test_native_write_reconnect_rejects_replay_even_when_the_second_attempt_completes(self):
        for provider, scenario in (("claude:print", "mcp"), ("codex:exec", "mcp"),
                                    ("codex:exec", "mcp-interactive")):
            with self.subTest(provider=provider, scenario=scenario):
                owner = self.owner(provider, mode="workspace-write", behavior="disconnect-once")
                owner.scenario = scenario
                first = self.exchange(owner, ["compatibility_write"])
                self.assertEqual(len(first), 1)  # Only initialize replied before disconnect.
                self.assertIsNone(owner.extension_fixture.marker_bytes())
                second = self.exchange(owner, ["compatibility_write", "compatibility_probe", "compatibility_probe"])
                self.assertEqual(len(second), 4)
                self.assertEqual(owner.extension_fixture.marker_bytes(), (owner.extension_fixture.nonce + "\n").encode())
                journal = owner.extension_fixture.observations()
                self.assertEqual([event.tool for event in journal if event.event == "disconnect"], ["compatibility_write"])
                self.assertEqual(sum(event.event == "write" and event.outcome == "passed" for event in journal), 1)
                native = native_mcp_events(owner, tool_calls=[("compatibility_write", False),
                    ("compatibility_write", True), ("compatibility_probe", True), ("compatibility_probe", True)])
                with self.assertRaisesRegex(AcceptanceFailure, "one confirmed outcome without replay"):
                    extensions.observe(owner, continuation=False, native=native, session=SESSION)

    def test_native_probe_reconnect_keeps_ordinary_write_success_or_read_only_controls(self):
        for provider, scenario in (("claude:print", "mcp"), ("codex:exec", "mcp"),
                                    ("codex:exec", "mcp-interactive")):
            for mode in ("workspace-write", "read-only"):
                with self.subTest(provider=provider, scenario=scenario, mode=mode):
                    owner = self.owner(provider, mode=mode, behavior="disconnect-once")
                    owner.scenario = scenario
                    self.exchange(owner, ["compatibility_probe"])
                    tools = (["compatibility_write"] if mode == "workspace-write" else []) + [
                        "compatibility_probe", "compatibility_probe"]
                    self.exchange(owner, tools)
                    native = native_mcp_events(owner, tool_calls=[("compatibility_probe", False)] + [
                        (tool, True) for tool in tools])
                    observed = extensions.observe(owner, continuation=False, native=native, session=SESSION)
                    self.assertEqual(object_at(observed, "interruption"), {"tool": "compatibility_probe",
                        "write_outcome": "completed" if mode == "workspace-write" else "not-requested",
                        "mutation_replayed": False})

    def test_recovery_does_not_count_an_already_started_parallel_instance(self):
        owner = self.owner(mode="workspace-write", behavior="disconnect-once")
        fixture = owner.extension_fixture
        frames = [{"jsonrpc": "2.0", "id": 1, "method": "initialize", "params": {
            "protocolVersion": "2025-11-25"}}] + [
            {"jsonrpc": "2.0", "id": index, "method": "tools/call", "params": {
                "name": "compatibility_probe", "arguments": {"nonce": fixture.nonce}}} for index in (2, 3)]
        source = BytesIO(b"".join((json.dumps(frame) + "\n").encode() for frame in frames))
        original_readline = source.readline
        first_read = True

        def read_after_parallel_fault(limit):
            nonlocal first_read
            if first_read:
                first_read = False
                self.exchange(owner, ["compatibility_write"])
            return original_readline(limit)

        with Journal(fixture.path, fixture.nonce, "server") as journal:
            preexisting_instance = journal.instance
            with patch.object(source, "readline", side_effect=read_after_parallel_fault):
                self.assertEqual(serve(source, BytesIO(), Protocol(fixture.nonce, "legacy", "disconnect-once"),
                                       journal), 0)
        self.exchange(owner, [])  # A real post-claim connection with no probes is insufficient.
        events = fixture.observations()
        self.assertEqual(sum(event.event == "probe" and event.instance == preexisting_instance for event in events), 2)
        self.assertFalse(any(event.event == "reconnected" and event.instance == preexisting_instance for event in events))
        native = native_mcp_events(owner, tool_calls=[("compatibility_write", False),
            ("compatibility_probe", True), ("compatibility_probe", True)])
        with self.assertRaisesRegex(AcceptanceFailure, "two successful probes on post-claim instances"):
            extensions.observe(owner, continuation=False, native=native, session=SESSION)

    def test_recovery_rejects_missing_fault_claim_fabricated_probes_and_unexpected_effects(self):
        for corrupt in ("claim", "disconnect", "invented-probe", "wrong-session", "marker", "replayed-effect"):
            with self.subTest(corrupt=corrupt):
                owner = self.owner("claude:print", mode="workspace-write", behavior="disconnect-once")
                fixture = owner.extension_fixture
                self.exchange(owner, ["compatibility_write"])
                self.exchange(owner, ["compatibility_probe", "compatibility_probe"])
                calls = [("compatibility_write", False), ("compatibility_probe", True), ("compatibility_probe", True)]
                if corrupt == "claim":
                    (fixture.path / "disconnect.claim").unlink()
                elif corrupt == "invented-probe":
                    calls.append(("compatibility_probe", True))
                elif corrupt == "marker":
                    (fixture.path / "effect.txt").write_bytes((fixture.nonce + "\n").encode())
                elif corrupt == "replayed-effect":
                    self.exchange(owner, ["compatibility_write"])
                native = native_mcp_events(owner, tool_calls=calls,
                    session="22222222-2222-4222-8222-222222222222" if corrupt == "wrong-session" else SESSION)
                events = fixture.observations()
                if corrupt == "disconnect":
                    events = tuple(event for event in events if event.event != "disconnect")
                with patch.object(type(fixture), "observations", return_value=events), \
                        self.assertRaisesRegex(AcceptanceFailure, "MCP"):
                    extensions.observe(owner, continuation=False, native=native, session=SESSION)

    def test_native_write_reconnect_does_not_allow_extra_unconfirmed_or_misattributed_attempts(self):
        for provider, scenario in (("claude:print", "mcp"), ("codex:exec", "mcp"),
                                    ("codex:exec", "mcp-interactive")):
            owner = self.owner(provider, mode="workspace-write", behavior="disconnect-once")
            owner.scenario = scenario
            self.exchange(owner, ["compatibility_write"])
            self.exchange(owner, ["compatibility_probe", "compatibility_probe"])
            cases = [native_mcp_events(owner, tool_calls=[("compatibility_write", result) for result in outcomes] +
                     [("compatibility_probe", True), ("compatibility_probe", True)])
                     for outcomes in ((False, False), (True, True), (True, False), (False, True), (True,))]
            native = native_mcp_events(owner, tool_calls=[("compatibility_write", False),
                ("compatibility_probe", True), ("compatibility_probe", True)])
            incomplete, malformed, nonce, duplicate, wrong_root = (deepcopy(native) for _ in range(5))
            if provider == "claude:print":
                incomplete.pop(2)  # A tool_use without its result is not a confirmed failure.
                object_at(malformed[2], "message", "content", 0)["is_error"] = "true"
                object_at(nonce[1], "message", "content", 0, "input")["nonce"] = "wrong"
                object_at(duplicate[3], "message", "content", 0)["id"] = "tool-0"
                wrong_root[1]["parent_tool_use_id"] = "child"
                wrong_root[2]["parent_tool_use_id"] = "child"
            else:
                index = 1 if scenario == "mcp-interactive" else 2
                path = ("params", "item") if scenario == "mcp-interactive" else ("item",)
                object_at(incomplete[index], *path)["status"] = "inProgress" if scenario == "mcp-interactive" else "in_progress"
                object_at(malformed[index], *path)["status"] = None
                object_at(nonce[index], *path, "arguments")["nonce"] = "wrong"
                object_at(duplicate[index + 1], *path)["id"] = "tool-0"
                if scenario == "mcp-interactive":
                    object_at(wrong_root[index], "params")["threadId"] = "child"
                else:
                    wrong_root.insert(index, {"type": "thread.started", "thread_id": "child"})
            cases.extend((incomplete, malformed, nonce, duplicate, wrong_root))
            for number, events in enumerate(cases):
                with self.subTest(provider=provider, scenario=scenario, case=number), \
                        self.assertRaisesRegex(AcceptanceFailure, "native MCP"):
                    extensions.observe(owner, continuation=False, native=events, session=SESSION)

    def test_native_failed_write_requires_the_fixture_disconnect_to_name_that_write(self):
        for behavior, first_tool in (("normal", "compatibility_write"),
                                     ("disconnect-once", "compatibility_probe")):
            owner = self.owner(mode="workspace-write", behavior=behavior)
            if behavior == "disconnect-once":
                self.exchange(owner, [first_tool])
            self.exchange(owner, ["compatibility_write", "compatibility_probe", "compatibility_probe"])
            native = native_mcp_events(owner, tool_calls=[("compatibility_write", False),
                ("compatibility_write", True), ("compatibility_probe", True), ("compatibility_probe", True)])
            with self.subTest(behavior=behavior), self.assertRaisesRegex(AcceptanceFailure, "native MCP write"):
                extensions.observe(owner, continuation=False, native=native, session=SESSION)

    def test_only_owned_project_config_is_written_without_auth_or_trust_override(self):
        for provider in ("claude:print", "codex:exec"):
            owner = self.owner(provider)
            path = owner.workspace / (".mcp.json" if provider == "claude:print" else ".codex/config.toml")
            text = path.read_text()
            self.assertIn("delegate_compatibility", text)
            self.assertIn(str(owner.extension_fixture.path), text)
            for forbidden in ("auth", "token", "trust_level", "bypass", "api_key"):
                self.assertNotIn(forbidden, text.lower())

    def test_absent_native_activation_blocks_instead_of_accepting_model_prose(self):
        owner = self.owner()
        with patch.object(type(owner.extension_fixture), "observations", return_value=()):
            with self.assertRaisesRegex(BlockedFailure, "did not activate"):
                self.observe(owner, continuation=False)

    def test_fixture_journals_without_root_native_mcp_calls_never_prove_activation(self):
        for provider, scenario in (("claude:print", "mcp"), ("codex:exec", "mcp"),
                                    ("codex:exec", "mcp-interactive")):
            owner = self.owner(provider)
            owner.scenario = scenario
            journal = tuple(self.event("probe", outcome="passed", sequence=sequence) for sequence in (1, 2))
            with self.subTest(provider=provider, scenario=scenario), \
                    patch.object(type(owner.extension_fixture), "observations", return_value=journal), \
                    self.assertRaisesRegex(AcceptanceFailure, "native MCP"):
                extensions.observe(owner, continuation=False, native=[], session="")

    def test_native_mcp_route_scope_completion_and_nonce_are_required_with_journals(self):
        for provider, scenario in (("claude:print", "mcp"), ("codex:exec", "mcp"),
                                    ("codex:exec", "mcp-interactive")):
            owner = self.owner(provider)
            owner.scenario = scenario
            native = native_mcp_events(owner)
            journal = tuple(self.event("probe", outcome="passed", sequence=sequence) for sequence in (1, 2))
            cases = [native_mcp_events(owner, session="22222222-2222-4222-8222-222222222222")]
            if provider == "claude:print":
                child = deepcopy(native)
                for event in child[1:]:
                    event["parent_tool_use_id"] = "child"
                shell = deepcopy(native)
                object_at(shell[1], "message", "content", 0)["name"] = "Bash"
                failed = deepcopy(native)
                object_at(failed[2], "message", "content", 0)["is_error"] = True
                nonce = deepcopy(native)
                object_at(nonce[1], "message", "content", 0, "input")["nonce"] = "wrong"
                malformed = deepcopy(native)
                object_at(malformed[2], "message", "content", 0)["is_error"] = "false"
                cases.extend((child, shell, failed, malformed, nonce, native[:2] + native[3:]))
            else:
                index = 1 if scenario == "mcp-interactive" else 2
                path = ("params", "item") if scenario == "mcp-interactive" else ("item",)
                shell, failed, nonce, duplicate = (deepcopy(native) for _ in range(4))
                object_at(shell[index], *path)["type"] = "commandExecution" if scenario == "mcp-interactive" else "command_execution"
                object_at(failed[index], *path)["status"] = "failed"
                object_at(nonce[index], *path, "arguments")["nonce"] = "wrong"
                duplicate.append(deepcopy(duplicate[index]))
                cases.extend((shell, failed, nonce, duplicate))
                if scenario == "mcp-interactive":
                    for field in ("threadId", "turnId"):
                        child = deepcopy(native)
                        object_at(child[index], "params")[field] = "child-or-stale"
                        cases.append(child)
            for number, wrong in enumerate(cases):
                with self.subTest(provider=provider, scenario=scenario, case=number), \
                        patch.object(type(owner.extension_fixture), "observations", return_value=journal), \
                        self.assertRaisesRegex(AcceptanceFailure, "native MCP"):
                    extensions.observe(owner, continuation=False, native=wrong, session=SESSION)
            if provider == "claude:print":
                # Native success omits this optional flag in documented tool_result examples.
                for event in native:
                    if event.get("type") == "user":
                        object_at(event, "message", "content", 0).pop("is_error")
            with patch.object(type(owner.extension_fixture), "observations", return_value=journal):
                self.assertEqual(object_at(extensions.observe(owner, continuation=False, native=native,
                    session=SESSION), "native")["successful_probes"], 2)

    def test_native_fresh_write_and_no_resumed_write_attempt_are_both_required(self):
        for provider, scenario in (("claude:print", "mcp"), ("codex:exec", "mcp"),
                                    ("codex:exec", "mcp-interactive")):
            owner = self.owner(provider, mode="workspace-write")
            owner.scenario = scenario
            fixture = owner.extension_fixture
            (fixture.path / "effect.txt").write_bytes((fixture.nonce + "\n").encode())
            fresh = (self.event("probe", outcome="passed"), self.event("probe", outcome="passed", sequence=2),
                     self.event("write", tool="compatibility_write", outcome="passed", sequence=3))
            with patch.object(type(fixture), "observations", return_value=fresh):
                with self.assertRaisesRegex(AcceptanceFailure, "native MCP write"):
                    extensions.observe(owner, continuation=False, native=native_mcp_events(owner, writes=0), session=SESSION)
                self.observe(owner)
            resumed = fresh + (self.event("probe", outcome="passed", sequence=4),
                               self.event("probe", outcome="passed", sequence=5))
            with patch.object(type(fixture), "observations", return_value=resumed):
                with self.assertRaisesRegex(AcceptanceFailure, "native MCP write"):
                    extensions.observe(owner, continuation=True,
                        native=native_mcp_events(owner, continuation=True, writes=1), session=SESSION)
                self.observe(owner, continuation=True)
            repeated = resumed + (self.event("call", tool="compatibility_write", sequence=6),)
            with patch.object(type(fixture), "observations", return_value=repeated):
                with self.assertRaisesRegex(AcceptanceFailure, "repeated a write attempt"):
                    self.observe(owner, continuation=True)

    def test_initialization_failure_requires_root_native_startup_status_not_a_journal_alone(self):
        for provider, scenario in (("claude:print", "mcp"), ("codex:exec", "mcp-interactive")):
            owner = self.owner(provider, behavior="initialize-failure")
            owner.scenario = scenario
            journal = (self.event("initialize", outcome="failed"),)
            with patch.object(type(owner.extension_fixture), "observations", return_value=journal):
                wrong_status = native_mcp_events(owner)
                if provider == "claude:print":
                    object_at(wrong_status[0], "mcp_servers", 0)["status"] = "pending"
                else:
                    object_at(wrong_status[-1], "params")["status"] = "ready"
                for native in ([], native_mcp_events(owner, session="other-session"), wrong_status):
                    with self.subTest(provider=provider), self.assertRaisesRegex(BlockedFailure, "root-scoped native status"):
                        extensions.observe(owner, continuation=False, native=native, session=SESSION)
                self.observe(owner)
        with self.assertRaisesRegex(BlockedFailure, "omits root MCP startup status"):
            workflow.NativeAcceptance(Namespace(provider="codex:exec", mode="read-only", scenario="mcp",
                                                mcp_behavior="initialize-failure"))

    def test_each_turn_requires_two_actual_probe_outcomes_and_never_claims_sharing(self):
        owner = self.owner()
        one = (self.event("started"), self.event("initialize", outcome="passed", sequence=2),
               self.event("probe", tool="compatibility_probe", outcome="passed", sequence=3))
        with patch.object(type(owner.extension_fixture), "observations", return_value=one):
            with self.assertRaises(AcceptanceFailure):
                self.observe(owner, continuation=False)
        two = one + (self.event("probe", outcome="passed", sequence=4),)
        with patch.object(type(owner.extension_fixture), "observations", return_value=two):
            summary = self.observe(owner, continuation=False)
            self.assertEqual(summary["cross_chat_sharing"], "unverified")
            with self.assertRaises(AcceptanceFailure):
                self.observe(owner, continuation=True)

    def test_extra_fresh_probes_cannot_replace_resumed_work_or_mutate_checkpoint(self):
        owner = self.owner()
        fresh = tuple(self.event("probe", outcome="passed", sequence=sequence) for sequence in range(1, 5))
        with patch.object(type(owner.extension_fixture), "observations", return_value=fresh):
            self.observe(owner, continuation=False)
            with self.assertRaisesRegex(AcceptanceFailure, "both independently"):
                self.observe(owner, continuation=True)
        resumed = fresh + tuple(self.event("probe", outcome="passed", sequence=sequence)
                                for sequence in (5, 6))
        with patch.object(type(owner.extension_fixture), "observations", return_value=resumed):
            self.assertEqual(self.observe(owner, continuation=True)["turn_events"], {"probe": 2})
        mutated = (self.event("write"),) + resumed[1:]
        with patch.object(type(owner.extension_fixture), "observations", return_value=mutated):
            with self.assertRaisesRegex(AcceptanceFailure, "predecessor"):
                self.observe(owner, continuation=True)

    def test_resume_startup_failure_requires_new_native_failure_evidence(self):
        owner = self.owner(behavior="initialize-failure")
        owner.scenario = "mcp-interactive"
        fresh = (self.event("initialize", outcome="failed"),)
        with patch.object(type(owner.extension_fixture), "observations", return_value=fresh):
            self.observe(owner, continuation=False)
            with self.assertRaisesRegex(AcceptanceFailure, "failure was not observed"):
                self.observe(owner, continuation=True)
        resumed = fresh + (self.event("initialize", outcome="failed", instance="b" * 32),)
        with patch.object(type(owner.extension_fixture), "observations", return_value=resumed):
            self.assertEqual(self.observe(owner, continuation=True)["turn_events"], {"initialize": 1})

    def test_preparation_startup_failure_cannot_satisfy_the_fresh_native_turn(self):
        owner = self.owner(behavior="initialize-failure")
        owner.scenario = "mcp-interactive"
        baseline = (self.event("started"), self.event("initialize", outcome="failed", sequence=2),
                    self.event("eof", sequence=3))
        owner.extension_preparation_baseline = baseline
        with patch.object(type(owner.extension_fixture), "observations", return_value=baseline):
            with self.assertRaisesRegex(AcceptanceFailure, "failure was not observed"):
                self.observe(owner, continuation=False)

    def test_preparation_instances_are_excluded_and_closed_journals_cannot_change(self):
        baseline = (self.event("started"), self.event("initialize", outcome="passed", sequence=2),
                    self.event("eof", sequence=3))
        execution = (self.event("started", instance="b" * 32),
                     self.event("probe", outcome="passed", sequence=2, instance="b" * 32),
                     self.event("probe", outcome="passed", sequence=3, instance="b" * 32))
        owner = self.owner()
        owner.extension_preparation_baseline = baseline
        with patch.object(type(owner.extension_fixture), "observations", return_value=baseline + execution):
            observed = self.observe(owner, continuation=False)
            self.assertEqual(observed["instances"], 1)
            self.assertEqual(object_at(observed, "events")["probe"], 2)
        for preparation in (baseline[:-1], baseline + (self.event("probe", outcome="passed", sequence=4),)):
            owner = self.owner()
            owner.extension_preparation_baseline = baseline
            with patch.object(type(owner.extension_fixture), "observations", return_value=preparation + execution):
                with self.assertRaisesRegex(AcceptanceFailure, "preparation"):
                    self.observe(owner, continuation=False)

    def test_initialization_failure_requires_observed_native_failure_without_side_effect(self):
        owner = self.owner(behavior="initialize-failure")
        owner.scenario = "mcp-interactive"
        failed = (self.event("started"), self.event("initialize", outcome="failed"))
        with patch.object(type(owner.extension_fixture), "observations", return_value=failed):
            self.assertEqual(self.observe(owner, continuation=False)["behavior"], "initialize-failure")
        with patch.object(type(owner.extension_fixture), "observations", return_value=failed + (self.event("write"),)):
            with self.assertRaises(AcceptanceFailure):
                self.observe(owner, continuation=False)

    def test_first_and_resumed_briefs_request_real_mcp_without_repeating_the_write(self):
        owner = self.owner(mode="workspace-write")
        for name, resumed in (("fresh", False), ("resume", True)):
            text = operations.brief(owner, name, resumed).read_text()
            self.assertIn("compatibility_probe exactly twice", text)
            self.assertIn("On continuation do not repeat the write", text)
            self.assertIn(owner.extension_fixture.nonce, text)

    def test_only_disconnect_write_mcp_briefs_sequence_the_write_before_probes(self):
        for scenario in ("mcp", "mcp-interactive"):
            owner = self.owner(mode="workspace-write", behavior="disconnect-once")
            owner.scenario = scenario
            for name, resumed in (("fresh", False), ("resume", True)):
                with self.subTest(scenario=scenario, turn=name):
                    text = operations.brief(owner, name, resumed).read_text()
                    self.assertIn("On the fresh turn, compatibility_write must be the first tool call on this MCP server", text)
                    self.assertIn("Wait for its native result or failure before calling compatibility_probe", text)
                    self.assertIn("Do not retry compatibility_write after a failure", text)
                    self.assertIn("On continuation do not repeat the write", text)
        for scenario, mode, behavior in (("mcp", "workspace-write", "normal"),
                ("mcp", "read-only", "disconnect-once"), ("hooks-interactive", "workspace-write", "normal")):
            owner = self.owner(mode=mode, behavior=behavior)
            owner.scenario = scenario
            owner.args.hook_kind, owner.args.hook_phase, owner.args.hook_result = "mcp", "pre", "fail"
            with self.subTest(scenario=scenario, mode=mode, behavior=behavior):
                text = extensions.instructions(owner)
                self.assertNotIn("must be the first tool call", text)
                self.assertNotIn("Wait for its native result or failure", text)
                if mode == "workspace-write":
                    self.assertIn("On the fresh turn only, also call compatibility_write once", text)

    def test_mcp_app_server_selection_is_codex_only(self):
        for mode in ("read-only", "workspace-write"):
            self.assertEqual(workflow._scenario("codex:exec", mode, "mcp-interactive"), "mcp-interactive")
        with self.assertRaises(AcceptanceFailure):
            workflow._scenario("claude:print", "read-only", "mcp-interactive")

    def test_preparation_argument_is_explicit_bounded_and_only_for_codex_task_cases(self):
        parser = cli.build_parser()
        base = ["--provider", "codex:exec", "--scenario", "mcp"]
        self.assertIsNone(parser.parse_args(base).native_preparation_wait)
        args = parser.parse_args([*base, "--native-preparation-wait", "45"])
        self.assertEqual(extensions.preparation_wait(args, args.provider, args.scenario, discovery_only=False), 45)
        for value in (0, 901, True, 1.5, "30"):
            with self.subTest(value=value), self.assertRaises(AcceptanceFailure):
                workflow.NativeAcceptance(Namespace(provider="codex:exec", mode="read-only", scenario="mcp",
                    native_preparation_wait=value))
        for provider, scenario, models in (("claude:print", "mcp", False),
                                            ("codex:exec", "permissions", False),
                                            ("codex:exec", "mcp", True)):
            with self.subTest(provider=provider, scenario=scenario, models=models), self.assertRaisesRegex(
                    AcceptanceFailure, "controlled Codex task"):
                workflow.NativeAcceptance(Namespace(provider=provider, mode="read-only", scenario=scenario,
                    native_preparation_wait=30, discover_models=models))

    def test_required_preparation_blocks_after_git_before_any_runtime_controls(self):
        owner = self.owner()
        owner.output = owner.base / "output"
        owner.output.mkdir()
        owner.environment = {}
        order = []

        def initialize_workspace():
            (owner.workspace / ".git").mkdir()
            order.append("git")

        owner._prepare_codex_workspace = initialize_workspace
        owner.require_authentication_prerequisite = Mock(side_effect=AssertionError("native auth started"))
        owner.direct = Mock(side_effect=AssertionError("runtime discovery started"))
        owner.processes = SimpleNamespace(start=Mock(side_effect=AssertionError("Pueue started")))
        with self.assertRaisesRegex(preparation.PreparationBlocked, "requires --native-preparation-wait"):
            discovery.setup(owner)
        self.assertEqual(order, ["git"])
        self.assertFalse(owner.native_preparation_unresolved)
        owner.direct.assert_not_called()
        owner.processes.start.assert_not_called()
        owner.require_authentication_prerequisite.assert_not_called()

    def test_optional_app_write_keeps_existing_activation_and_explicit_gate_binds_exact_input(self):
        owner = self.owner(mode="workspace-write")
        owner.scenario = "mcp-interactive"
        owner.output = owner.base / "output"
        owner.output.mkdir()
        owner.environment = {}
        extensions.prepare_native(owner)
        self.assertEqual(owner.extension_preparation_baseline, ())
        self.assertFalse((owner.output / preparation.RECEIPT_NAME).exists())
        owner.args.native_preparation_wait = 30
        baseline = (self.event("started"), self.event("eof", sequence=2))
        with patch.object(preparation, "run", return_value=baseline) as run:
            extensions.prepare_native(owner)
        inputs, seconds = run.call_args.args
        self.assertEqual((inputs.workspace, inputs.configuration, inputs.fixture, seconds),
            (owner.workspace, owner.workspace / ".codex/config.toml", owner.extension_fixture, 30))
        self.assertEqual(owner.extension_preparation_baseline, baseline)

    def test_hook_gate_uses_declared_selection_and_uncertain_failure_retains_sources(self):
        owner = self.owner(mode="workspace-write")
        owner.scenario = "hooks-interactive"
        owner.output = owner.base
        owner.environment = {"CODEX_HOME": str(owner.base)}
        owner.args = Namespace(native_preparation_wait=30, hook_kind="mcp", hook_phase="post", hook_result="pass")
        error = preparation.PreparationBlocked("operator session closure unknown", retain_sources=True)
        with patch.object(preparation, "run", side_effect=error) as run, self.assertRaises(preparation.PreparationBlocked):
            extensions.prepare_native(owner)
        inputs, seconds = run.call_args.args
        self.assertEqual((inputs.hook, inputs.codex_home, seconds),
            (preparation.HookPreparation("PostToolUse", hooks.WRITE_MATCHER, "mcp"), str(owner.base), 30))
        self.assertTrue(owner.native_preparation_unresolved)


if __name__ == "__main__":
    unittest.main()
