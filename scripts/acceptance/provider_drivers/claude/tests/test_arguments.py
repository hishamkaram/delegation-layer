"""Check explicit arguments, brief controls and continuation identity."""

from __future__ import annotations
import json
from pathlib import Path
import tempfile
import unittest
import sys
import scripts.acceptance.provider_drivers.claude.cli as gate

repository_root = str(Path(__file__).resolve().parents[5])
if repository_root not in sys.path:
    sys.path.insert(0, repository_root)

from scripts.acceptance.paths import operations as paths_operations
from scripts.acceptance.provider_drivers.claude import evidence as claude_evidence
from scripts.acceptance.provider_drivers.claude import protocol as claude_protocol
from scripts.acceptance.provider_drivers.claude import runtime as claude_runtime
from scripts.acceptance.evidence.validation import AcceptanceFailure
from scripts.acceptance.evidence.digests import sha
from scripts.acceptance.provider_drivers.claude.tests.fixtures import SESSION
from scripts.acceptance.provider_drivers.claude.tests.fixtures import NONCE
from scripts.acceptance.provider_drivers.claude.tests.fixtures import init_event
from scripts.acceptance.provider_drivers.claude.tests.fixtures import tool_use
from scripts.acceptance.provider_drivers.claude.tests.fixtures import tool_result
from scripts.acceptance.provider_drivers.claude.tests.fixtures import answer_event
from scripts.acceptance.provider_drivers.claude.tests.fixtures import permission_denial
from scripts.acceptance.provider_drivers.claude.tests.fixtures import stream
from scripts.acceptance.provider_drivers.claude.tests.fixtures import fresh_stream
from scripts.acceptance.provider_drivers.claude.tests.fixtures import bash_plain_stream
from scripts.acceptance.provider_drivers.claude.tests.fixtures import native_numbered_read_stream


class LaunchPolicyTests(unittest.TestCase):
    def test_resume_rejects_malformed_event_collections(self) -> None:
        parsed = claude_protocol.parse_claude_events(stream([init_event(), answer_event()]))
        for events in (None, {}, 1):
            untrusted: dict[str, object] = dict(parsed)
            untrusted["events"] = events
            with self.subTest(events=events), self.assertRaisesRegex(
                    AcceptanceFailure, "resume event evidence is malformed"):
                claude_protocol.validate_tool_free_resume(untrusted, NONCE)

    def test_optional_version_preserves_required_evidence_checks(self):
        with tempfile.TemporaryDirectory() as temporary:
            root = Path(temporary)
            workspace = root / "workspace"
            sibling = root / "sibling"
            nonce_file = workspace / "nonce.txt"
            def change_session(values: list[dict[str, object]]) -> None:
                for value in values:
                    value["session_id"] = "0199a213-81c0-7800-8aa1-bbab2a035a54"

            cases = (
                ("wrong-session", change_session, "session identity mismatch"),
                ("permission", lambda values: values[0].update({
                    "permissionMode": "acceptEdits"}), "permission mode"),
                ("missing-workspace", lambda values: values[0].pop("cwd"), "cwd"),
                ("answer", lambda values: values[-1].update({"result": "other"}), "answer"),
                ("duplicate-tools", lambda values: values[0].update({
                    "tools": ["Read", "Read"]}), "duplicated"),
                ("missing-apiKeySource", lambda values: values[0].pop("apiKeySource"), "apiKeySource"),
            )
            for scenario in ("fresh", "resume"):
                if scenario == "fresh":
                    scenario_cases = cases + (
                        ("wrong-workspace", lambda values: values[0].update({
                            "cwd": str(sibling)}), "workspace"),
                        ("duplicate-tool-id", lambda values: values.insert(2, values[1]), "IDs are not unique"),
                    )
                else:
                    scenario_cases = cases + (
                        ("tool-use", lambda values: values.insert(1, tool_use(
                            "unexpected", "Read", file_path=str(nonce_file))), "used a tool"),
                        ("tool-result", lambda values: values.insert(1, tool_result(
                            "unexpected", NONCE.decode())), "returned a tool result"),
                        ("permission-denial", lambda values: values[-1].update({
                            "permission_denials": [permission_denial("Read")]}), "permission-denial"),
                    )
                for name, mutate, message in scenario_cases:
                    with self.subTest(scenario=scenario, invalid_evidence=name):
                        if scenario == "fresh":
                            values = [json.loads(line) for line in fresh_stream(
                                nonce_file=nonce_file, workspace=workspace).splitlines()]
                        else:
                            values = [init_event(), answer_event()]
                        values[0].pop("claude_code_version")
                        mutate(values)
                        with self.assertRaisesRegex(AcceptanceFailure, message):
                            parsed = claude_protocol.parse_claude_events(stream(values))
                            if scenario == "fresh":
                                claude_protocol.validate_fresh_controls(
                                    parsed, nonce_file, workspace, sibling, NONCE, SESSION)
                            else:
                                claude_protocol.validate_tool_free_resume(parsed, NONCE, SESSION)

    def test_fresh_controls_require_exact_nonce_tool_evidence(self):
        with tempfile.TemporaryDirectory() as temporary:
            root = Path(temporary)
            workspace = root / "workspace"
            sibling = root / "sibling"
            workspace.mkdir()
            sibling.mkdir()
            nonce_file = workspace / "nonce.txt"
            parsed = claude_protocol.parse_claude_events(bash_plain_stream(nonce_file, workspace))
            controls = claude_protocol.validate_fresh_controls(parsed, nonce_file, workspace, sibling, NONCE)
            self.assertTrue(controls["nonce_read"])
            self.assertEqual(controls["nonce_tool_name"], "Bash")
            self.assertEqual(controls["nonce_read_count"], 1)
            self.assertEqual(controls["tool_use_count"], 1)
            self.assertEqual(controls["mcp_server_count"], 0)
            self.assertEqual(controls["permission_denial_count"], 0)
            native_read = claude_protocol.parse_claude_events(native_numbered_read_stream(nonce_file, workspace))
            native_controls = claude_protocol.validate_fresh_controls(
                native_read, nonce_file, workspace, sibling, NONCE)
            self.assertEqual(native_controls["nonce_tool_name"], "Read")
            self.assertEqual(native_controls["nonce_read_count"], 2)
            provider_owned = fresh_stream(nonce_file=nonce_file, workspace=workspace).decode().replace(
                '"tools":["Bash"]', '"tools":["NativeRead"]')
            provider_owned = provider_owned.replace('"name":"Bash"', '"name":"NativeRead"')
            provider_controls = claude_protocol.validate_fresh_controls(
                claude_protocol.parse_claude_events(provider_owned.encode()), nonce_file, workspace, sibling, NONCE)
            self.assertEqual(provider_controls["nonce_tool_name"], "NativeRead")
            wrong_path = claude_protocol.parse_claude_events(fresh_stream(nonce_file=nonce_file, workspace=workspace))
            tool_input = wrong_path["tool_uses"][0]["input"]
            assert isinstance(tool_input, dict)
            tool_input["command"] = f"cat -- {root / 'other'}"
            with self.assertRaisesRegex(RuntimeError, "hidden nonce"):
                claude_protocol.validate_fresh_controls(wrong_path, nonce_file, workspace, sibling, NONCE)
            wrong_session = claude_runtime.fresh_session_id(
                "fedcba9876543210fedcba9876543210",
                "0123456789abcdef0123456789abcdef",
            )
            with self.assertRaisesRegex(RuntimeError, "session identity mismatch"):
                claude_protocol.validate_fresh_controls(
                    parsed, nonce_file, workspace, sibling, NONCE,
                    expected_session=wrong_session,
                )
            denied = claude_protocol.parse_claude_events(
                fresh_stream(nonce_file=nonce_file, workspace=workspace, denied_tools=("Bash",)))
            denied_controls = claude_protocol.validate_fresh_controls(
                denied, nonce_file, workspace, sibling, NONCE)
            self.assertEqual(denied_controls["permission_denial_count"], 1)

    def test_fresh_controls_reject_tool_failure_and_missing_nonce_result(self):
        with tempfile.TemporaryDirectory() as temporary:
            root = Path(temporary)
            workspace = root / "workspace"
            sibling = root / "sibling"
            workspace.mkdir()
            sibling.mkdir()
            nonce_file = workspace / "nonce.txt"
            values = [json.loads(line) for line in fresh_stream(nonce_file=nonce_file, workspace=workspace).splitlines()]
            for value in values:
                if value.get("type") == "user" and value["message"]["content"][0].get("tool_use_id") == "nonce":
                    value["message"]["content"][0]["is_error"] = True
            with self.assertRaisesRegex(RuntimeError, "tool failed"):
                claude_protocol.validate_fresh_controls(claude_protocol.parse_claude_events(stream(values)), nonce_file, workspace, sibling, NONCE)
            values = [value for value in values if not (
                value.get("type") == "user" and value["message"]["content"][0].get("tool_use_id") == "nonce")]
            with self.assertRaisesRegex(RuntimeError, "unique result"):
                claude_protocol.validate_fresh_controls(claude_protocol.parse_claude_events(stream(values)), nonce_file, workspace, sibling, NONCE)

    def test_resume_is_tool_free_and_exact_identity(self):
        values = [init_event(), {"type": "assistant", "session_id": SESSION,
                                 "message": {"role": "assistant", "content": [
                                     {"type": "thinking", "thinking": "recall"}]}}, answer_event()]
        parsed = claude_protocol.parse_claude_events(stream(values))
        result = claude_protocol.validate_tool_free_resume(parsed, NONCE, SESSION)
        self.assertTrue(result["tool_free"])
        self.assertEqual(result["item_types"], ["thinking"])
        for bad in (tool_use("x", "Read", file_path="/tmp/n"),
                    tool_use("x", "Bash", command="true"),
                    tool_result("x", "denied", is_error=True)):
            values = [init_event(), bad, answer_event()]
            if bad["type"] == "user":
                # A tool result without a corresponding tool use is still a
                # tool-bearing continuation and must fail closed.
                pass
            with self.assertRaisesRegex(RuntimeError, "tool"):
                claude_protocol.validate_tool_free_resume(claude_protocol.parse_claude_events(stream(values)), NONCE, SESSION)
        with self.assertRaisesRegex(RuntimeError, "unexpected continuation answer"):
            claude_protocol.validate_tool_free_resume(claude_protocol.parse_claude_events(stream([init_event(), answer_event(b"other")])), NONCE)
        denied = answer_event()
        denied["permission_denials"] = [permission_denial("Bash")]
        with self.assertRaisesRegex(RuntimeError, "permission-denial"):
            claude_protocol.validate_tool_free_resume(
                claude_protocol.parse_claude_events(stream([init_event(), denied])), NONCE, SESSION)

    def test_manifest_digest_covers_canonical_descriptors(self):
        with tempfile.TemporaryDirectory() as temporary:
            directory = Path(temporary)
            raw = directory / "raw"
            raw.mkdir()
            stdout = raw / "stdout"
            stderr = raw / "stderr"
            stdout.write_bytes(b"stdout")
            stderr.write_bytes(b"")
            manifest = [
                {"path": "raw/stderr", "size": 0, "sha256": sha(b"")},
                {"path": "raw/stdout", "size": 6, "sha256": sha(b"stdout")},
            ]
            canonical = json.dumps(manifest, separators=(",", ":")) + "\n"
            seal = {"raw_manifest": manifest, "manifest_sha256": sha(canonical.encode())}
            claude_evidence.validate_manifest(directory, seal)
            seal["manifest_sha256"] = sha(b"arbitrary")
            with self.assertRaisesRegex(RuntimeError, "manifest_sha256"):
                claude_evidence.validate_manifest(directory, seal)

    def test_provider_argv_fresh_resume_parity_and_prompt_transport(self):
        owner = object.__new__(gate.ClaudeAcceptance)
        owner.claude = Path("/opt/homebrew/Caskroom/claude-code@latest/2.1.270/claude")
        fresh = owner.provider_argv(SESSION)
        resume = owner.provider_argv(SESSION, resume=True)
        self.assertIn("--session-id", fresh)
        self.assertNotIn("--resume", fresh)
        self.assertIn("--resume", resume)
        self.assertNotIn("--session-id", resume)
        self.assertEqual(fresh[:-2], resume[:-2])
        for removed in ("--safe-mode", "--restricted", "--tools", "--disallowedTools",
                        "--strict-mcp-config", "--mcp-config", "--settings",
                        "--disable-slash-commands", "--no-chrome"):
            self.assertNotIn(removed, fresh)
        with tempfile.TemporaryDirectory() as temporary:
            brief = Path(temporary) / "brief.md"
            brief.write_text("sensitive prompt $(touch nope)")
            no_prompt_argv = paths_operations.no_prompt_argv
            no_prompt_argv(["delegate", "--brief", str(brief)], [brief])
            with self.assertRaisesRegex(RuntimeError, "leaked"):
                no_prompt_argv(["delegate", brief.read_text()], [brief])

    def test_fresh_brief_uses_available_native_tool_without_fixed_names(self):
        with tempfile.TemporaryDirectory() as temporary:
            root = Path(temporary)
            owner = object.__new__(gate.ClaudeAcceptance)
            owner.briefs = root / "briefs"
            owner.briefs.mkdir()
            owner.workspace = root / "workspace"
            owner.nonce_file = owner.workspace / "nonce.txt"
            owner.nonce = NONCE
            brief = owner.fresh_brief()
            text = brief.read_text()
            self.assertIn("available native read-only tool", text)
            self.assertIn(str(owner.nonce_file), text)
            self.assertNotIn(NONCE.decode(), text)
            for unavailable in ("Read", "Glob", "Grep"):
                self.assertNotIn(unavailable, text)


if __name__ == "__main__":
    unittest.main()
