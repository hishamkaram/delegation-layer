"""Require identity, native terminal evidence and usage from the stream."""

from __future__ import annotations
import json
from pathlib import Path
import tempfile
import unittest
import sys

repository_root = str(Path(__file__).resolve().parents[5])
if repository_root not in sys.path:
    sys.path.insert(0, repository_root)

from scripts.acceptance.provider_drivers.claude import evidence as claude_evidence
from scripts.acceptance.provider_drivers.claude import protocol as claude_protocol
from scripts.acceptance.provider_drivers.claude import runtime as claude_runtime
from scripts.acceptance.evidence.validation import AcceptanceFailure
from scripts.acceptance.evidence.json_decoder import unique_object
from scripts.acceptance.provider_drivers.claude.tests.fixtures import SESSION
from scripts.acceptance.provider_drivers.claude.tests.fixtures import NONCE
from scripts.acceptance.provider_drivers.claude.tests.fixtures import init_event
from scripts.acceptance.provider_drivers.claude.tests.fixtures import tool_use
from scripts.acceptance.provider_drivers.claude.tests.fixtures import tool_result
from scripts.acceptance.provider_drivers.claude.tests.fixtures import answer_event
from scripts.acceptance.provider_drivers.claude.tests.fixtures import stream
from scripts.acceptance.provider_drivers.claude.tests.fixtures import fresh_stream


class StreamEvidenceTests(unittest.TestCase):
    def test_duplicate_key_oracle_matches_go_simple_fold(self):
        for raw, expected in (
                ('{"ß":1,"ss":2}', {"ß": 1, "ss": 2}),
                ('{"ﬀ":1,"ff":2}', {"ﬀ": 1, "ff": 2})):
            with self.subTest(raw=raw):
                self.assertEqual(json.loads(raw, object_pairs_hook=unique_object), expected)
        for keys in (("K", "K"), ("session_id", "Session_ID")):
            with self.subTest(keys=keys), self.assertRaises(AcceptanceFailure):
                json.loads(json.dumps({keys[0]: 1, keys[1]: 2}),
                           object_pairs_hook=unique_object)
        # U+ A7CE/U+ A7CF is a cased pair added in Unicode 17.0.0.  Python's
        # Unicode 16.0.0 tables do not know this pair, so a Python casefold()
        # based duplicate check would incorrectly accept it.
        with self.assertRaises(AcceptanceFailure):
            json.loads('{"\\uA7CE":1,"\\uA7CF":2}', object_pairs_hook=unique_object)

    def test_parser_requires_init_and_terminal_result(self):
        with tempfile.TemporaryDirectory() as temporary:
            root = Path(temporary)
            raw = fresh_stream(nonce_file=root / "nonce.txt", workspace=root)
            parsed = claude_protocol.parse_claude_events(raw)
            self.assertEqual(parsed["session_id"], SESSION)
            self.assertEqual(parsed["result_event"]["subtype"], "success")
            self.assertEqual(claude_protocol.validate_claude_result(parsed), NONCE)
            with self.assertRaisesRegex(RuntimeError, "system/init|init event"):
                claude_protocol.parse_claude_events(stream([answer_event()]))
            with self.assertRaisesRegex(RuntimeError, "terminal result"):
                claude_protocol.parse_claude_events(stream([init_event(), {
                    "type": "assistant", "session_id": SESSION,
                    "message": {"role": "assistant", "content": [
                        {"type": "text", "text": "answer"}]}}]))

    def test_result_predicate_rejects_errors_blank_assistant_only_and_bad_stop(self):
        with tempfile.TemporaryDirectory():
            for mutation, message in (
                    (lambda value: value.update({"subtype": "error_max_turns", "is_error": True}), "successful subtype"),
                    (lambda value: value.update({"is_error": True}), "is_error"),
                    (lambda value: value.update({"result": " \n"}), "blank"),
                    (lambda value: value.update({"stop_reason": "max_tokens"}), "incomplete")):
                values = [init_event(), answer_event()]
                mutation(values[-1])
                if message == "is_error":
                    with self.assertRaisesRegex(RuntimeError, "is_error"):
                        claude_protocol.parse_claude_events(stream(values))
                    continue
                parsed = claude_protocol.parse_claude_events(stream(values))
                with self.assertRaisesRegex(RuntimeError, message):
                    claude_protocol.validate_claude_result(parsed)
            with self.assertRaisesRegex(RuntimeError, "nonempty errors"):
                values = [init_event(), answer_event()]
                values[-1]["errors"] = ["warning"]
                claude_protocol.parse_claude_events(stream(values))
            with self.assertRaisesRegex(RuntimeError, "substantive output"):
                claude_protocol.parse_claude_events(stream([
                    init_event(), answer_event(),
                    {"type": "assistant", "session_id": SESSION,
                     "message": {"role": "assistant", "content": [
                         {"type": "text", "text": "late"}]}}]))

    def test_conflicting_terminal_evidence_cannot_become_success(self):
        for value in (None, 0, "false"):
            result = answer_event()
            result["is_error"] = value
            with self.subTest(is_error=value), self.assertRaisesRegex(RuntimeError, "is_error"):
                claude_protocol.parse_claude_events(stream([init_event(), result]))
        for diagnostic in ("", " "):
            result = answer_event()
            result["errors"] = [diagnostic]
            with self.subTest(diagnostic=diagnostic), self.assertRaisesRegex(RuntimeError, "nonempty errors"):
                claude_protocol.parse_claude_events(stream([init_event(), result]))
        for subtype in ("interrupted", "error", "cancel"):
            event = {"type": "system", "subtype": subtype, "session_id": SESSION}
            with self.subTest(subtype=subtype), self.assertRaisesRegex(RuntimeError, "lifecycle"):
                claude_protocol.parse_claude_events(stream([init_event(), event, answer_event()]))
        for reason in ("interrupted", "abort", "new_stop_reason", "tool_use"):
            result = answer_event()
            result["stop_reason"] = reason
            parsed = claude_protocol.parse_claude_events(stream([init_event(), result]))
            with self.subTest(reason=reason), self.assertRaisesRegex(RuntimeError, "stop reason"):
                claude_protocol.validate_claude_result(parsed)
        with self.assertRaisesRegex(RuntimeError, "substantive output"):
            claude_protocol.parse_claude_events(stream([init_event(), answer_event(), tool_result("late", "late")]))

    def test_duplicate_keys_unknown_event_and_malformed_content_reject(self):
        duplicate = (b'{"type":"system","subtype":"init","session_id":"' +
                     SESSION.encode() + b'","tools":["Read"],"tools":["Read"]}')
        with self.assertRaisesRegex(RuntimeError, "duplicate JSON object key"):
            claude_protocol.parse_claude_events(duplicate)
        folded_top_level = (b'{"type":"system","subtype":"init","session_id":"' +
                            SESSION.encode() + b'","Session_ID":"' + SESSION.encode() + b'"}')
        folded_nested = b'{"type":"message","details":{"result":1,"RESULT":2}}'
        for folded in (folded_top_level, folded_nested):
            with self.assertRaisesRegex(RuntimeError, "duplicate JSON object key"):
                claude_protocol.parse_claude_events(folded)
        tolerated = claude_protocol.parse_claude_events(stream([init_event(), {"type": "message", "x": 1}, answer_event()]))
        self.assertEqual(tolerated["session_id"], SESSION)
        with self.assertRaisesRegex(RuntimeError, "lifecycle"):
            claude_protocol.parse_claude_events(stream([init_event(), {"type": "turn.progress"}, answer_event()]))
        trailing_identity = {"type": "system", "subtype": "status",
                             "session_id": "0199a213-81c0-7800-8aa1-bbab2a035a54"}
        with self.assertRaisesRegex(RuntimeError, "identity|precedes system/init"):
            claude_protocol.parse_claude_events(stream([init_event(), answer_event(), trailing_identity]))
        bad = tool_use("x", "Read", file_path="/x")
        message = bad["message"]
        assert isinstance(message, dict)
        message["content"][0]["input"] = []
        with self.assertRaisesRegex(RuntimeError, "input is not an object"):
            claude_protocol.parse_claude_events(stream([init_event(), bad, answer_event()]))

    def test_init_profile_preserves_identity_and_provider_owned_policy(self):
        with tempfile.TemporaryDirectory():
            parsed = claude_protocol.parse_claude_events(stream([init_event(), answer_event()]))
            profile = claude_protocol.validate_init_profile(parsed, SESSION)
            self.assertEqual(profile["tools"], ["Read", "Glob", "Grep"])
            self.assertEqual(profile["permission_mode"], "plan")
            self.assertEqual(parsed["init"].get("apiKeySource"), "none")
            for tools in (["Read", "Glob", "Grep", "Bash"], ["Read", "Glob"], ["Read", "Read", "Glob", "Grep"]):
                changed = init_event(tools=list(tools))
                changed_stream = claude_protocol.parse_claude_events(stream([changed, answer_event()]))
                if len(tools) != len(set(tools)):
                    with self.assertRaisesRegex(RuntimeError, "duplicated"):
                        claude_protocol.validate_init_profile(changed_stream)
                else:
                    claude_protocol.validate_init_profile(changed_stream)
            changed = claude_protocol.parse_claude_events(stream([init_event(permission="acceptEdits"), answer_event()]))
            with self.assertRaisesRegex(RuntimeError, "permission mode"):
                claude_protocol.validate_init_profile(changed)
            alias = init_event()
            alias["permission_mode"] = alias.pop("permissionMode")
            with self.assertRaisesRegex(RuntimeError, "permission mode"):
                claude_protocol.validate_init_profile(claude_protocol.parse_claude_events(stream([alias, answer_event()])))
            changed = init_event()
            changed["mcp_servers"] = [{"name": "unexpected"}]
            profile = claude_protocol.validate_init_profile(claude_protocol.parse_claude_events(stream([changed, answer_event()])))
            self.assertEqual(profile["mcp_server_count"], 1)
            for source in ("env", None):
                changed = init_event()
                if source is None:
                    del changed["apiKeySource"]
                else:
                    changed["apiKeySource"] = source
                if source is None:
                    with self.assertRaisesRegex(RuntimeError, "apiKeySource"):
                        claude_protocol.validate_init_profile(
                            claude_protocol.parse_claude_events(stream([changed, answer_event()])))
                else:
                    self.assertEqual(
                        claude_protocol.validate_init_profile(
                            claude_protocol.parse_claude_events(stream([changed, answer_event()])))["api_key_source"],
                        source)

    def test_fresh_and_resume_accept_optional_version_metadata(self):
        with tempfile.TemporaryDirectory() as temporary:
            root = Path(temporary)
            workspace = root / "workspace"
            sibling = root / "sibling"
            nonce_file = workspace / "nonce.txt"
            for scenario in ("fresh", "resume"):
                for version_fields in ({}, {"claude_code_version": ""},
                                       {"claude_code_version": 42},
                                       {"claude_code_version": " 2.1.270 "},
                                       {"claude_code_version": "2.1.270"}):
                    with self.subTest(scenario=scenario, version_fields=version_fields):
                        if scenario == "fresh":
                            values = [json.loads(line) for line in fresh_stream(
                                nonce_file=nonce_file, workspace=workspace).splitlines()]
                        else:
                            values = [init_event(), answer_event()]
                        values[0].pop("claude_code_version")
                        values[0].update(version_fields)
                        parsed = claude_protocol.parse_claude_events(stream(values))
                        profile = claude_protocol.validate_init_profile(parsed, SESSION)
                        self.assertEqual(profile, {
                            "session_id": SESSION,
                            "tools": ["Bash"] if scenario == "fresh" else ["Read", "Glob", "Grep"],
                            "permission_mode": "plan", "api_key_source": "none",
                            "mcp_server_count": 0,
                        })
                        if scenario == "fresh":
                            controls = claude_protocol.validate_fresh_controls(
                                parsed, nonce_file, workspace, sibling, NONCE, SESSION)
                            self.assertTrue(controls["nonce_read"])
                            self.assertEqual(controls["nonce_read_count"], 1)
                        else:
                            controls = claude_protocol.validate_tool_free_resume(parsed, NONCE, SESSION)
                            self.assertTrue(controls["tool_free"])
                        self.assertEqual(controls["session_id"], SESSION)
                        self.assertNotIn("claude_code_version", controls)

    def test_parser_binds_preinit_identity_and_accepts_provider_owned_tools(self):
        preinit = {"type": "user", "session_id": "0199a213-81c0-7800-8aa1-bbab2a035a54",
                   "message": {"content": []}}
        with self.assertRaisesRegex(RuntimeError, "identity|precedes system/init"):
            claude_protocol.parse_claude_events(stream([preinit, init_event(), answer_event()]))
        provider_owned = tool_use("provider-owned", "Bash", command="true")
        parsed = claude_protocol.parse_claude_events(stream([init_event(), provider_owned, answer_event()]))
        self.assertEqual(parsed["tool_uses"][0]["name"], "Bash")
        malformed = tool_use("malformed", "", command="true")
        with self.assertRaisesRegex(RuntimeError, "no name"):
            claude_protocol.parse_claude_events(stream([init_event(), malformed, answer_event()]))

    def test_nullable_usage_envelopes_are_absent_and_fresh_session_is_uuidv5(self):
        result = answer_event()
        result["usage"] = None
        result["modelUsage"] = None
        parsed = claude_protocol.parse_claude_events(stream([init_event(), result]))
        self.assertIsNone(parsed["usage"])
        self.assertIsNone(parsed["model_usage"])
        self.assertEqual(claude_runtime.fresh_session_id(
            "fedcba9876543210fedcba9876543210", "0123456789abcdef0123456789abcdef"),
            "99b93a5f-a02f-5975-8eea-ea1dd72facb2")

    def test_empty_model_usage_does_not_invent_records(self):
        result = answer_event()
        result.pop("usage", None)
        result["modelUsage"] = {}
        parsed = claude_protocol.parse_claude_events(stream([init_event(), result]))
        for outcome in ({}, {"usage": None}, {"usage": []}):
            claude_evidence.validate_record_usage(outcome, parsed, "empty-model-usage")
        with self.assertRaisesRegex(AcceptanceFailure, "invented usage"):
            claude_evidence.validate_record_usage({"usage": [{}]}, parsed, "empty-model-usage")

    def test_record_usage_preserves_native_scopes_and_nullable_fields(self):
        init = init_event()
        init["model"] = "claude-test"
        result = answer_event()
        result.update({"duration_ms": 1500, "num_turns": 1, "total_cost_usd": 0.0012,
                       "usage": {"input_tokens": 11, "output_tokens": 3,
                                  "thinking_tokens": None, "total_tokens": None},
                       "modelUsage": {"claude-sonnet": {"inputTokens": 11,
                                                           "outputTokens": 3,
                                                           "costUSD": None}}})
        parsed = claude_protocol.parse_claude_events(stream([init, result]))
        usage: list[dict[str, object]] = [
            {"scope": "main-agent", "source": "provider-envelope", "reliability": "reported",
             "input_tokens": 11, "output_tokens": 3, "num_turns": 1,
             "duration_seconds": "1.5", "model": "claude-test"},
            {"scope": "whole-tree", "source": "provider-envelope", "reliability": "reported",
             "estimated_cost_usd": "0.0012"},
            {"scope": "whole-tree", "source": "provider-envelope", "reliability": "reported",
             "model": "claude-sonnet", "input_tokens": 11, "output_tokens": 3},
        ]
        outcome: dict[str, object] = {"usage": usage}
        claude_evidence.validate_record_usage(outcome, parsed, "usage")
        usage[0]["input_tokens"] = False
        with self.assertRaisesRegex(RuntimeError, "input_tokens"):
            claude_evidence.validate_record_usage(outcome, parsed, "usage")
        usage[0]["input_tokens"] = 11
        usage.pop()
        with self.assertRaisesRegex(RuntimeError, "omitted or synthesized"):
            claude_evidence.validate_record_usage(outcome, parsed, "usage")


if __name__ == "__main__":
    unittest.main()
