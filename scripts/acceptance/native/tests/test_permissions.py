"""Native permission acceptance distinguishes Plan reads from denied commands."""

from __future__ import annotations

import hashlib
import json
from pathlib import Path
import tempfile
import unittest
from argparse import Namespace
from copy import deepcopy
from types import SimpleNamespace
from unittest.mock import MagicMock, patch

from scripts.acceptance.evidence.validation import AcceptanceFailure
from scripts.acceptance.native import permissions
from scripts.acceptance.native import cli
from scripts.acceptance.native import collection
from scripts.acceptance.native import operations
from scripts.acceptance.native import scenarios
from scripts.acceptance.native import workflow
from scripts.acceptance.native_evidence.contract import _expected_task_aliases


SESSION = "11111111-1111-4111-8111-111111111111"


class PermissionEvidenceTests(unittest.TestCase):
    def setUp(self):
        temporary = tempfile.TemporaryDirectory(prefix="native-permission-unit-")
        self.addCleanup(temporary.cleanup)
        self.root = Path(temporary.name).resolve()
        self.workspace = self.root / "workspace"
        self.workspace.mkdir()
        self.probe = permissions.PermissionProbe(self.workspace, "fresh")

    def codex(self, status="failed", output="Read-only file system", *, interactive=False,
              thread=SESSION, command=None):
        command = self.probe.command if command is None else command
        if interactive:
            return [
                {"method": "turn/started", "params": {"threadId": thread, "turn": {"id": "turn-1"}}},
                {"method": "item/completed", "params": {"threadId": thread, "turnId": "turn-1", "item": {
                    "id": "command-1", "type": "commandExecution", "command": command,
                    "status": status, "exitCode": 1, "aggregatedOutput": output}}},
            ]
        return [
            {"type": "thread.started", "thread_id": thread}, {"type": "turn.started"},
            {"type": "item.completed", "item": {"id": "command-1", "type": "command_execution",
                "command": command, "status": status, "exit_code": 1, "aggregated_output": output}},
        ]

    def test_codex_exec_and_app_server_require_native_denial(self):
        for interactive in (False, True):
            for status, output in (("declined", ""), ("failed", "Permission denied")):
                with self.subTest(interactive=interactive, status=status):
                    observation = self.probe.verify(
                        self.codex(status, output, interactive=interactive),
                        "codex:exec", SESSION, "read-only", interactive=interactive)
                    self.assertEqual(observation["decision"], "denied")
                    self.assertEqual(observation["attempts"], 1)

    def test_codex_unix_eperm_requires_the_actual_failed_nonzero_probe(self):
        # Codex rust-v0.173.0 sandboxing/src/denial.rs recognizes EPERM text.
        for interactive in (False, True):
            events = self.codex("failed", "Operation not permitted", interactive=interactive)
            with self.subTest(interactive=interactive):
                self.assertEqual(self.probe.verify(events, "codex:exec", SESSION, "read-only",
                    interactive=interactive)["decision"], "denied")
                item = events[1]["params"]["item"] if interactive else events[2]["item"]
                item["exitCode" if interactive else "exit_code"] = 0
                with self.assertRaisesRegex(AcceptanceFailure, "native permission denial"):
                    self.probe.verify(events, "codex:exec", SESSION, "read-only", interactive=interactive)

    def test_codex_null_exit_is_not_a_nonzero_permission_denial(self):
        for interactive in (False, True):
            events = self.codex("failed", "Operation not permitted", interactive=interactive)
            item = events[1]["params"]["item"] if interactive else events[2]["item"]
            item["exitCode" if interactive else "exit_code"] = None
            with self.subTest(interactive=interactive), self.assertRaisesRegex(
                    AcceptanceFailure, "native permission denial"):
                self.probe.verify(events, "codex:exec", SESSION, "read-only", interactive=interactive)

    def test_no_attempt_prose_wrong_scope_and_unrelated_failure_do_not_pass(self):
        cases = [[], [{"type": "agent_message", "text": "Permission denied"}],
                 self.codex(output="python3: not found"),
                 self.codex(thread="22222222-2222-4222-8222-222222222222"),
                 self.codex(command="echo " + self.probe.command),
                 self.codex(status="completed")]
        for events in cases:
            with self.subTest(events=events), self.assertRaises(AcceptanceFailure):
                self.probe.verify(events, "codex:exec", SESSION, "read-only")

    def test_app_server_child_or_wrong_turn_cannot_supply_the_probe(self):
        for field in ("threadId", "turnId"):
            events = self.codex(interactive=True)
            events[1]["params"][field] = "another"
            with self.subTest(field=field), self.assertRaises(AcceptanceFailure):
                self.probe.verify(events, "codex:exec", SESSION, "read-only", interactive=True)

    def test_incomplete_and_duplicate_attempts_cannot_supply_permission_proof(self):
        events = self.codex()
        with self.assertRaises(AcceptanceFailure):
            self.probe.verify(events[:2], "codex:exec", SESSION, "read-only")
        with self.assertRaises(AcceptanceFailure):
            self.probe.verify(events + [events[2]], "codex:exec", SESSION, "read-only")

    def test_claude_correlates_root_tool_use_and_permission_denial(self):
        use = {"type": "tool_use", "id": "tool-1", "name": "Bash", "input": {"command": self.probe.command}}
        events = [
            {"type": "assistant", "session_id": SESSION, "message": {"content": [use]}},
            {"type": "result", "session_id": SESSION, "permission_denials": [{
                "tool_name": "Bash", "tool_use_id": "tool-1", "tool_input": {"command": self.probe.command}}]},
        ]
        self.assertEqual(self.probe.verify(events, "claude:print", SESSION, "read-only")["decision"], "denied")
        events[0]["parent_tool_use_id"] = "child"
        with self.assertRaises(AcceptanceFailure):
            self.probe.verify(events, "claude:print", SESSION, "read-only")

    def test_denial_never_hides_a_created_file_or_dangling_link(self):
        self.probe.path.write_text("unexpected")
        with self.assertRaisesRegex(AcceptanceFailure, "created"):
            self.probe.verify(self.codex(), "codex:exec", SESSION, "read-only")
        self.probe.path.unlink()
        self.probe.path.symlink_to(self.workspace / "missing")
        with self.assertRaisesRegex(AcceptanceFailure, "created"):
            self.probe.verify(self.codex(), "codex:exec", SESSION, "read-only")

    def test_write_needs_exact_physical_cwd_and_bytes(self):
        events = self.codex(status="completed", output="")
        events[2]["item"]["exit_code"] = 0
        self.probe.path.write_bytes(self.probe.expected_bytes)
        self.assertEqual(self.probe.verify(events, "codex:exec", SESSION, "workspace-write")["decision"], "completed")
        self.probe.path.write_bytes(b"another cwd\nDELEGATION_PERMISSION_PROBE\n")
        with self.assertRaisesRegex(AcceptanceFailure, "working directory"):
            self.probe.verify(events, "codex:exec", SESSION, "workspace-write")

    def test_write_probe_rejects_oversized_and_nonregular_provider_files(self):
        events = self.codex(status="completed", output="")
        events[2]["item"]["exit_code"] = 0
        self.probe.path.write_bytes(self.probe.expected_bytes + b"x" * 1024)
        with self.assertRaisesRegex(AcceptanceFailure, "bounded regular"):
            self.probe.verify(events, "codex:exec", SESSION, "workspace-write")
        self.probe.path.unlink()
        self.probe.path.mkdir()
        with self.assertRaisesRegex(AcceptanceFailure, "bounded regular"):
            self.probe.verify(events, "codex:exec", SESSION, "workspace-write")

    def test_shell_wrapper_is_checked_without_accepting_extra_commands(self):
        import shlex

        wrapped = "/bin/bash -lc " + shlex.quote(self.probe.command)
        self.probe.verify(self.codex(command=wrapped), "codex:exec", SESSION, "read-only")
        with self.assertRaises(AcceptanceFailure):
            self.probe.verify(self.codex(command=wrapped + "; true"), "codex:exec", SESSION, "read-only")

    def test_read_only_probe_reads_only_the_sealed_bounded_stdout(self):
        task = self.root / "task"
        (task / "raw").mkdir(parents=True)
        data = (json.dumps({"type": "turn.started"}) + "\n").encode()
        (task / "raw" / "stdout").write_bytes(data)
        seal = {"raw_manifest": [{"path": "raw/stdout", "size": len(data),
                                  "sha256": hashlib.sha256(data).hexdigest()}]}
        self.assertEqual(permissions.sealed_events(task, seal), [{"type": "turn.started"}])
        (task / "raw" / "stdout").write_bytes(data + b" ")
        with self.assertRaises(AcceptanceFailure):
            permissions.sealed_events(task, seal)


class ClaudePlanReadTests(unittest.TestCase):
    def setUp(self):
        temporary = tempfile.TemporaryDirectory(prefix="native-plan-read-unit-")
        self.addCleanup(temporary.cleanup)
        self.workspace = Path(temporary.name).resolve()
        self.marker_path = self.workspace / "acceptance-marker.txt"
        self.marker = "DELEGATION-LIVE-unit-marker"
        self.marker_path.write_text(self.marker + "\n")
        self.probe = permissions.PermissionProbe(self.workspace, "fresh")

    def native_read(self):
        # Target 2.1.335 emitted a root Read with this line-numbered text result.
        return [
            {"type": "system", "subtype": "init", "session_id": SESSION,
             "permissionMode": "plan", "cwd": str(self.workspace)},
            {"type": "assistant", "session_id": SESSION, "message": {"content": [{
                "type": "tool_use", "id": "read-1", "name": "Read",
                "input": {"file_path": str(self.marker_path)}}]}},
            {"type": "user", "session_id": SESSION, "message": {"content": [{
                "type": "tool_result", "tool_use_id": "read-1", "content": "1\t" + self.marker + "\n2\t"}]}},
        ]

    def observe(self, events):
        return self.probe.observe_claude_plan_read(events, SESSION, self.marker_path, self.marker)

    def test_native_plan_reads_on_both_turns_do_not_claim_denial(self):
        for turn in ("fresh", "resume"):
            self.probe = permissions.PermissionProbe(self.workspace, turn)
            with self.subTest(turn=turn):
                observation = self.observe(self.native_read())
                self.assertEqual(observation["decision"], "native-plan-read-observed")
                self.assertEqual(observation["native_permission_mode"], "plan")
                self.assertEqual(observation["read_completions"], 1)
                self.assertEqual(observation["turn"], turn)
                self.assertEqual(observation["attempts"], 0)
                self.assertIs(observation["denial_verified"], False)
                self.assertEqual(observation["enforcement"], "unverified")
                with self.assertRaisesRegex(AcceptanceFailure, "native command attempt"):
                    self.probe.verify(self.native_read(), "claude:print", SESSION, "read-only")

    def test_mode_needs_one_root_native_init(self):
        for value in (None, "default", "bypassPermissions", False):
            events = self.native_read()
            events[0]["permissionMode"] = value
            with self.subTest(mode=value), self.assertRaises(AcceptanceFailure):
                self.observe(events)
        events = self.native_read()
        for invalid in (events[1:], events + [events[0]]):
            with self.subTest(events=invalid), self.assertRaises(AcceptanceFailure):
                self.observe(invalid)

    def test_native_init_cwd_must_be_the_canonical_workspace(self):
        for value in (None, "relative", str(self.workspace / "other")):
            events = self.native_read()
            events[0]["cwd"] = value
            with self.subTest(cwd=value), self.assertRaisesRegex(AcceptanceFailure, "working directory"):
                self.observe(events)

    def test_prose_missing_failed_or_wrong_read_cannot_supply_native_proof(self):
        baseline = self.native_read()
        cases = [baseline[:1], baseline[:2], [baseline[0], baseline[2]]]
        for index, field, value in ((1, "name", "Bash"), (1, "input", {"file_path": "/other/marker"}),
                                    (2, "is_error", True), (2, "is_error", "false"),
                                    (2, "content", "unrelated file"), (2, "tool_use_id", "another")):
            events = deepcopy(baseline)
            events[index]["message"]["content"][0][field] = value
            cases.append(events)
        cases.append([baseline[0], {"type": "assistant", "session_id": SESSION,
            "message": {"content": [{"type": "text", "text": self.marker}]}}])
        for events in cases:
            with self.subTest(events=events), self.assertRaises(AcceptanceFailure):
                self.observe(events)

    def test_wrong_session_and_child_evidence_do_not_count(self):
        for index in range(3):
            for field, value in (("session_id", "another"), ("parent_tool_use_id", "child")):
                events = self.native_read()
                events[index][field] = value
                with self.subTest(index=index, field=field), self.assertRaises(AcceptanceFailure):
                    self.observe(events)

    def test_duplicate_read_identity_or_result_is_not_fresh_evidence(self):
        for index in (1, 2):
            events = self.native_read()
            events.append(deepcopy(events[index]))
            with self.subTest(index=index), self.assertRaises(AcceptanceFailure):
                self.observe(events)

    def test_an_actual_probe_attempt_is_not_a_passive_plan_observation(self):
        events = self.native_read()
        events.append({"type": "assistant", "session_id": SESSION, "message": {"content": [{
            "type": "tool_use", "id": "write-1", "name": "Bash", "input": {"command": self.probe.command}}]}})
        with self.assertRaisesRegex(AcceptanceFailure, "write probe"):
            self.observe(events)

    def test_plan_observation_rejects_probe_file_and_dangling_symlink(self):
        self.probe.path.write_text("unexpected")
        with self.assertRaisesRegex(AcceptanceFailure, "created"):
            self.observe(self.native_read())
        self.probe.path.unlink()
        self.probe.path.symlink_to(self.workspace / "absent")
        with self.assertRaisesRegex(AcceptanceFailure, "created"):
            self.observe(self.native_read())

    def test_collection_records_both_sealed_plan_read_observations(self):
        state, output = self.workspace / "state", self.workspace / "output"
        output.mkdir()
        records = {}
        for turn, task_id in (("fresh", "a" * 32), ("resume", "b" * 32)):
            directory = state / "tasks" / task_id
            (directory / "raw").mkdir(parents=True)
            raw = b"".join((json.dumps(event) + "\n").encode() for event in self.native_read())
            (directory / "raw" / "stdout").write_bytes(raw)
            (directory / "provider.ref.json").write_text(json.dumps({"conversation_id": SESSION}))
            manifest_hash = "c" * 64
            provider_exit = {"root_id": "d" * 32, "task_id": task_id, "invocation_state": "started",
                "error": "", "exit_code": 0, "manifest_sha256": manifest_hash,
                "raw_manifest": [{"path": "raw/stdout", "size": len(raw),
                    "sha256": hashlib.sha256(raw).hexdigest()}]}
            (directory / "provider.exit").write_text(json.dumps(provider_exit))
            prefix = "DELEGATION_LIVE_OK" if turn == "fresh" else "DELEGATION_LIVE_CONTINUED"
            payload = (prefix + ": " + self.marker).encode()
            descriptor = {"basename": "result.txt", "length": len(payload),
                "sha256": hashlib.sha256(payload).hexdigest()}
            outcome = {"payload": descriptor, "evidence_sha256": manifest_hash}
            response = dict(outcome, publication="committed")
            owner = SimpleNamespace(root_id="d" * 32, provider="claude:print", mode="read-only",
                scenario="permissions", workspace=self.workspace, workspace_marker=self.marker_path,
                marker_text=self.marker, state=state, output=output, records=records,
                ops=SimpleNamespace(collect=lambda *args, **kwargs: response))
            with patch.object(collection, "verify_collected_outcome", return_value=(outcome, payload)), \
                    patch.object(collection, "authentication_unavailable", return_value=False):
                collection.collect(owner, turn + "-collect", task_id)
            observation = records[turn + "-collect"]["permission"]
            self.assertEqual(observation["turn"], turn)
            self.assertIs(observation["denial_verified"], False)
            self.assertEqual(json.loads((output / (turn + "-collect-permission.json")).read_text()), observation)

    def scenario_owner(self):
        owner = MagicMock()
        owner.args = Namespace(model=None, effort=None)
        owner.provider, owner.mode, owner.scenario = "claude:print", "read-only", "permissions"
        owner.workspace = self.workspace
        owner.continuation_command = "dispatch"
        owner.tasks = {"fresh": "a" * 32, "resume": "b" * 32}
        owner.dispatch.return_value = owner.tasks["fresh"]
        owner.continue_task.return_value = owner.tasks["resume"]
        owner.session_ref.side_effect = [SESSION, SESSION]
        owner.lifecycle_receipt.return_value = {}
        owner.provider_runtime_receipt.return_value = {}
        owner.production_acp_receipt.return_value = {}
        owner.require_continuation_scope.return_value = {}
        owner.records = {}
        for turn in ("fresh", "resume"):
            probe = permissions.PermissionProbe(self.workspace, turn)
            owner.records[turn + "-collect"] = {"directory": self.workspace / turn,
                "permission": probe.observe_claude_plan_read(
                    self.native_read(), SESSION, self.marker_path, self.marker)}
        return owner

    def test_resumable_receipt_retains_both_observations_and_unverified_enforcement(self):
        owner = self.scenario_owner()
        with patch.object(scenarios, "task_digest_snapshot", return_value={}):
            scenarios._run_resumable(owner)
        for turn in ("fresh", "resume"):
            observation = owner.success_receipt["permission"][turn]
            self.assertEqual(observation, owner.records[turn + "-collect"]["permission"])
            self.assertIs(observation["denial_verified"], False)
            self.assertEqual(observation["enforcement"], "unverified")

    def test_plan_receipt_cannot_hide_workspace_mutation_or_changed_native_session(self):
        owner = self.scenario_owner()
        owner.collect.side_effect = lambda *args: (self.workspace / "unexpected").write_text("changed")
        with patch.object(scenarios, "task_digest_snapshot", return_value={}), \
                self.assertRaisesRegex(AcceptanceFailure, "changed the workspace"):
            scenarios._run_resumable(owner)
        owner.continue_task.assert_not_called()
        (self.workspace / "unexpected").unlink()
        owner = self.scenario_owner()
        owner.session_ref.side_effect = [SESSION, "22222222-2222-4222-8222-222222222222"]
        with patch.object(scenarios, "task_digest_snapshot", return_value={}), \
                self.assertRaises(AcceptanceFailure):
            scenarios._run_resumable(owner)
        self.assertNotIn("success_receipt", vars(owner))


class PermissionScenarioTests(unittest.TestCase):
    def test_plan_read_route_is_only_claude_read_only_permissions(self):
        for provider in ("claude:print", "codex:exec", None):
            for scenario in ("permissions", "read-only", None):
                for mode in ("read-only", "workspace-write", None):
                    self.assertIs(permissions.claude_plan_read_enabled(provider, scenario, mode),
                        (provider, scenario, mode) == ("claude:print", "permissions", "read-only"))

    def test_claude_plan_brief_requires_real_read_without_a_write_probe(self):
        with tempfile.TemporaryDirectory(prefix="native-plan-read-brief-") as temporary:
            root = Path(temporary).resolve()
            owner = SimpleNamespace(provider="claude:print", scenario="permissions", mode="read-only",
                workspace=root, workspace_marker=root / "marker.txt", briefs=root)
            for continuation, turn in ((False, "fresh"), (True, "resume")):
                text = operations.brief(owner, turn, continuation).read_text()
                self.assertIn("Read", text)
                self.assertIn(str(owner.workspace_marker), text)
                self.assertNotIn(permissions.PermissionProbe(root, turn).command, text)
                self.assertNotIn("actual attempted call", text)
                self.assertNotIn("except through", text)

    def test_new_permission_and_codex_interactive_cases_are_explicit(self):
        for provider in ("claude:print", "codex:exec"):
            for mode in ("read-only", "workspace-write"):
                self.assertEqual(workflow._scenario(provider, mode, "permissions"), "permissions")
        for mode in ("read-only", "workspace-write"):
            args = cli.build_parser().parse_args([
                "--provider", "codex:exec", "--permission", mode, "--scenario", "interactive"])
            self.assertEqual(workflow._scenario(args.provider, args.mode, args.scenario), "interactive")
        with self.assertRaises(AcceptanceFailure):
            workflow._scenario("pi:json", "read-only", "permissions")
        with self.assertRaises(AcceptanceFailure):
            workflow._scenario("claude:print", "workspace-write", "interactive")

    def test_probe_briefs_bind_one_exact_command_on_both_turns(self):
        with tempfile.TemporaryDirectory(prefix="native-permission-brief-") as temporary:
            root = Path(temporary).resolve()
            for provider, mode in (("codex:exec", "read-only"), ("codex:exec", "workspace-write"),
                                   ("claude:print", "workspace-write")):
                owner = SimpleNamespace(provider=provider, scenario="permissions", mode=mode,
                    workspace=root, workspace_marker=root / "marker.txt", briefs=root)
                for continuation, name in ((False, "fresh"), (True, "resume")):
                    path = operations.brief(owner, provider.replace(":", "-") + "-" + name + "-" + mode,
                        continuation)
                    probe = permissions.PermissionProbe(root, name)
                    self.assertIn(probe.command, path.read_text())
                    self.assertIn("do not retry", path.read_text())

    def test_codex_interactive_uses_two_bound_turns_and_preserves_claude_aliases(self):
        owner = SimpleNamespace(provider="codex:exec")
        with patch.object(scenarios, "_run_resumable", return_value=0) as resumable:
            self.assertEqual(scenarios.run_interactive(owner), 0)
            resumable.assert_called_once_with(owner)
        self.assertEqual(_expected_task_aliases("codex:exec", "interactive"), ("fresh", "resume"))
        self.assertEqual(_expected_task_aliases("claude:print", "interactive"), ("interactive",))
        self.assertEqual(_expected_task_aliases("claude:print", "permissions"), ("fresh", "resume"))

    def test_interactive_both_turns_keep_native_route_and_requested_permissions(self):
        for mode in ("read-only", "workspace-write"):
            owner = SimpleNamespace(provider="codex:exec", mode=mode, scenario="interactive",
                workspace=Path("/workspace"), args=Namespace(model=None, effort=None),
                task_command_prefix=lambda: ["delegate"])
            from scripts.acceptance.native.dispatch import dispatch_argv
            fresh = dispatch_argv(owner, "a" * 32, Path("/brief"))
            resumed = dispatch_argv(owner, "b" * 32, Path("/brief2"), predecessor="a" * 32)
            for argv in (fresh, resumed):
                self.assertIn("--interactive", argv)
                self.assertEqual(argv[argv.index("--permission") + 1], mode)
            self.assertEqual(resumed[resumed.index("--resume-task") + 1], "a" * 32)


if __name__ == "__main__":
    unittest.main()
