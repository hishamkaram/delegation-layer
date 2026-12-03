"""Permission acceptance needs a native attempted action and independent effects."""

from __future__ import annotations

import hashlib
import json
from pathlib import Path
import tempfile
import unittest
from argparse import Namespace
from types import SimpleNamespace
from unittest.mock import patch

from scripts.acceptance.evidence.validation import AcceptanceFailure
from scripts.acceptance.native import permissions
from scripts.acceptance.native import cli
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


class PermissionScenarioTests(unittest.TestCase):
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
            for mode in ("read-only", "workspace-write"):
                owner = SimpleNamespace(provider="codex:exec", scenario="permissions", mode=mode,
                    workspace=root, workspace_marker=root / "marker.txt", briefs=root)
                for continuation, name in ((False, "fresh"), (True, "resume")):
                    path = operations.brief(owner, name + "-" + mode, continuation)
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
