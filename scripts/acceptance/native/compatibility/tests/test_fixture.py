"""Exercise the installed-Python helper boundary, not a mocked provider result."""

from __future__ import annotations

import json
from pathlib import Path
import shlex
import sys
import tempfile
import unittest
import uuid

from scripts.acceptance.directories.operations import DirectoryOwner
from scripts.acceptance.evidence.bounded_files import BoundedReadError
from scripts.acceptance.native.compatibility.fixture import (
    Behavior, CompatibilityFixture, Era, FixtureError, MAX_MESSAGE_BYTES,
)
from scripts.acceptance.native.compatibility.server import Protocol
from scripts.acceptance.processes.operations import Processes


NONCE = "c" * 32
PYTHON = Path(sys.executable).resolve()


def request(identifier: int, method: str, params: dict[str, object] | None = None) -> dict[str, object]:
    return {"jsonrpc": "2.0", "id": identifier, "method": method, "params": params or {}}


def initialize() -> dict[str, object]:
    return request(1, "initialize", {"protocolVersion": "2025-11-25", "capabilities": {},
                   "clientInfo": {"name": "PRIVATE_INPUT_NOT_FOR_AUDIT", "version": "1"}})


def call(identifier: int, name: str, **arguments: object) -> dict[str, object]:
    return request(identifier, "tools/call", {"name": name, "arguments": {"nonce": NONCE, **arguments}})


class CompatibilityFixtureTests(unittest.TestCase):
    def setUp(self) -> None:
        self.owner = DirectoryOwner()
        parent = Path(tempfile.gettempdir()).resolve()
        self.root = parent / ("delegate-compatibility-test-" + uuid.uuid4().hex)
        self.owner.create("compatibility contract test", self.root, parent)
        token = self.owner.create("fixture state", self.root / "state", self.root)
        self.fixture = CompatibilityFixture(token, NONCE)
        self.processes = Processes(self.root / "captures", owner=self.owner, environment_keys_only=True)
        self.addCleanup(self.cleanup)

    def cleanup(self) -> None:
        pending = self.processes.drain(timeout=5)
        if pending or not self.processes.finished_naturally():
            self.owner.release()
            raise AssertionError("fixture closure unresolved; retained " + str(self.root))
        self.owner.rollback()

    def server(self, frames: list[dict[str, object]] | bytes, *, era: Era = "legacy",
               behavior: Behavior = "normal", expected: int = 0):
        registration = self.fixture.mcp_registration(PYTHON, era=era, behavior=behavior)
        command, arguments = registration["command"], registration["args"]
        if not isinstance(command, str) or not isinstance(arguments, list):
            raise AssertionError("fixture registration is malformed")
        data = (frames if isinstance(frames, bytes) else
                b"".join((json.dumps(frame) + "\n").encode() for frame in frames))
        process = self.processes.run("mcp", [command, *arguments], self.root,
                                     stdin=data, expected=expected)
        return [json.loads(line) for line in process.output().splitlines()]

    def test_legacy_initialize_and_actual_tool_side_effect_are_independently_observed(self) -> None:
        frames: list[dict[str, object]] = [initialize(), {"jsonrpc": "2.0", "method": "notifications/initialized"},
                  request(2, "tools/list"), call(3, "compatibility_probe"), call(4, "compatibility_write")]
        result = self.server(frames)
        self.assertEqual([frame["id"] for frame in result], [1, 2, 3, 4])
        self.assertEqual(result[0]["result"]["protocolVersion"], "2025-11-25")
        self.assertEqual({tool["name"] for tool in result[1]["result"]["tools"]},
                         {"compatibility_probe", "compatibility_write", "compatibility_hook"})
        tool_hints = {tool["name"]: tool["annotations"]["readOnlyHint"]
                      for tool in result[1]["result"]["tools"]}
        self.assertEqual(tool_hints, {"compatibility_probe": True, "compatibility_write": False,
                                    "compatibility_hook": True})
        self.assertEqual(result[2]["result"]["content"], [{"type": "text", "text": NONCE}])
        self.assertEqual(self.fixture.marker_bytes(), (NONCE + "\n").encode())
        events = self.fixture.observations()
        self.assertEqual([event.event for event in events],
                         ["started", "initialize", "initialized", "list", "call", "probe", "call", "write", "eof"])
        self.assertEqual(len({event.instance for event in events}), 1)
        self.assertEqual(len({event.pid for event in events}), 1)
        audit = b"".join(path.read_bytes() for path in self.fixture.path.glob("*.jsonl"))
        self.assertNotIn(b"PRIVATE_INPUT_NOT_FOR_AUDIT", audit)

    def test_legacy_rejects_modern_discovery_then_initializes_on_the_same_connection(self) -> None:
        frames: list[dict[str, object]] = [request(0, "server/discover", {"_meta": {
            "io.modelcontextprotocol/protocolVersion": "2026-07-28"}}), initialize(),
            {"jsonrpc": "2.0", "method": "notifications/initialized"},
            request(2, "tools/list"), call(3, "compatibility_probe"), call(4, "compatibility_write")]
        result = self.server(frames)
        self.assertEqual([frame["id"] for frame in result], [0, 1, 2, 3, 4])
        self.assertEqual(result[0]["error"]["code"], -32601)
        self.assertEqual(result[1]["result"]["protocolVersion"], "2025-11-25")
        self.assertIn("tools", result[2]["result"])
        self.assertEqual(result[3]["result"]["content"], [{"type": "text", "text": NONCE}])
        self.assertEqual(self.fixture.marker_bytes(), (NONCE + "\n").encode())
        events = self.fixture.observations()
        self.assertEqual([event.event for event in events], ["started", "discovery-rejected", "initialize",
            "initialized", "list", "call", "probe", "call", "write", "eof"])
        self.assertEqual(events[1].outcome, "failed")
        self.assertEqual(len({event.instance for event in events}), 1)

    def test_legacy_discovery_rejection_does_not_initialize_or_enable_tools(self) -> None:
        result = self.server([request(1, "server/discover"), call(2, "compatibility_write")], expected=2)
        self.assertEqual([frame["error"]["code"] for frame in result], [-32601, -32002])
        self.assertIsNone(self.fixture.marker_bytes())
        self.assertEqual([event.event for event in self.fixture.observations()],
                         ["started", "discovery-rejected", "protocol-error"])

    def test_legacy_requires_initialize_before_tool_use(self) -> None:
        result = self.server([call(1, "compatibility_write")], expected=2)
        self.assertEqual(len(result), 1)
        self.assertEqual(result[0]["error"]["code"], -32002)
        self.assertIsNone(self.fixture.marker_bytes())
        events = self.fixture.observations()
        self.assertEqual([event.event for event in events], ["started", "protocol-error"])
        self.assertEqual(events[1].outcome, "failed")

    def test_pre_initialize_ping_does_not_initialize_or_enable_tools(self) -> None:
        result = self.server([request(0, "ping"), call(1, "compatibility_write")], expected=2)
        self.assertEqual(result[0], {"jsonrpc": "2.0", "id": 0, "result": {}})
        self.assertEqual(result[1]["error"]["code"], -32002)
        self.assertIsNone(self.fixture.marker_bytes())
        self.assertEqual([event.event for event in self.fixture.observations()], ["started", "protocol-error"])

    def test_pre_initialize_ping_preserves_the_later_legacy_handshake(self) -> None:
        result = self.server([request(0, "ping"), initialize(), call(2, "compatibility_probe")])
        self.assertEqual(result[0], {"jsonrpc": "2.0", "id": 0, "result": {}})
        self.assertEqual(result[1]["result"]["protocolVersion"], "2025-11-25")
        self.assertEqual(result[2]["result"]["content"], [{"type": "text", "text": NONCE}])

    def test_modern_discovery_allows_tool_use_without_legacy_initialize(self) -> None:
        result = self.server([request(1, "server/discover", {"_meta": {
            "io.modelcontextprotocol/protocolVersion": "2026-07-28"}}),
            request(2, "tools/list"), call(3, "compatibility_probe")], era="modern")
        self.assertEqual(result[0]["result"]["supportedVersions"], ["2026-07-28"])
        self.assertEqual(result[0]["result"]["cacheScope"], "private")
        self.assertEqual(result[2]["result"]["isError"], False)
        self.assertEqual([event.event for event in self.fixture.observations()],
                         ["started", "discover", "list", "call", "probe", "eof"])

    def test_modern_per_request_version_metadata_does_not_require_discovery(self) -> None:
        result = self.server([request(1, "tools/list", {"_meta": {
            "io.modelcontextprotocol/protocolVersion": "2026-07-28"}}),
            call(2, "compatibility_probe")], era="modern")
        self.assertIn("tools", result[0]["result"])
        self.assertFalse(result[1]["result"]["isError"])

    def test_failed_initialization_never_allows_the_tool_side_effect(self) -> None:
        result = self.server([initialize(), call(2, "compatibility_write")], behavior="initialize-failure")
        self.assertEqual([frame["error"]["code"] for frame in result], [-32603, -32002])
        self.assertIsNone(self.fixture.marker_bytes())
        self.assertEqual(self.fixture.observations()[1].outcome, "failed")

    def test_disconnect_precedes_effect_and_a_new_connection_is_observable(self) -> None:
        first = self.server([initialize(), call(2, "compatibility_write")], behavior="disconnect-once")
        self.assertEqual(len(first), 1)
        self.assertIsNone(self.fixture.marker_bytes())
        second = self.server([initialize(), call(2, "compatibility_write")], behavior="disconnect-once")
        self.assertEqual(second[1]["result"]["isError"], False)
        self.assertEqual(self.fixture.marker_bytes(), (NONCE + "\n").encode())
        events = self.fixture.observations()
        self.assertEqual(len({event.instance for event in events}), 2)
        self.assertEqual(sum(event.event == "disconnect" for event in events), 1)
        self.assertEqual(sum(event.event == "write" for event in events), 1)

    def test_nonce_validation_and_exclusive_side_effect_prevent_duplicate_success(self) -> None:
        result = self.server([initialize(), call(2, "compatibility_write", nonce="d" * 32),
                              call(3, "compatibility_write"), call(4, "compatibility_write")])
        self.assertEqual(result[1]["error"]["code"], -32602)
        self.assertEqual(result[2]["result"]["isError"], False)
        self.assertEqual(result[3]["error"]["code"], -32602)
        self.assertEqual([event.outcome for event in self.fixture.observations() if event.event == "write"],
                         ["passed", "failed"])

    def test_mcp_hook_reports_failure_without_claiming_to_undo_prior_work(self) -> None:
        result = self.server([initialize(), call(2, "compatibility_hook", phase="pre", fail=True),
                              call(3, "compatibility_write"),
                              call(4, "compatibility_hook", phase="post", fail=True),
                              call(5, "compatibility_hook", phase="post", fail=False)])
        self.assertTrue(result[1]["result"]["isError"])
        self.assertTrue(result[3]["result"]["isError"])
        self.assertFalse(result[4]["result"]["isError"])
        self.assertEqual(self.fixture.marker_bytes(), (NONCE + "\n").encode())
        self.assertEqual([(event.phase, event.outcome) for event in self.fixture.observations() if event.event == "hook"],
                         [("pre", "failed"), ("post", "failed"), ("post", "passed")])

    def test_command_hook_exit_and_evidence_preserve_pre_post_distinction(self) -> None:
        for event, expected in (("PreToolUse", 1), ("PostToolUse", 1), ("PostToolUse", 0)):
            if event == "PostToolUse" and self.fixture.marker_bytes() is None:
                self.server([initialize(), call(2, "compatibility_write")])
            argv = self.fixture.command_hook_argv(PYTHON, event=event, fail=bool(expected))
            self.assertEqual(shlex.split(self.fixture.hook_command(PYTHON, event=event, fail=bool(expected))), argv)
            process = self.processes.run("hook", argv, self.root, expected=expected,
                stdin=json.dumps({"hook_event_name": event, "tool_name": "fixture-tool",
                                  "tool_input": {"private": "NOT_FOR_JOURNAL"}}).encode())
            self.assertEqual(process.output(), b"")
        hooks = [event for event in self.fixture.observations() if event.event == "hook"]
        self.assertEqual(sorted((event.phase, event.outcome) for event in hooks),
                         [("post", "failed"), ("post", "passed"), ("pre", "failed")])
        for path in self.fixture.path.glob("*.jsonl"):
            self.assertNotIn(b"NOT_FOR_JOURNAL", path.read_bytes())

    def test_invalid_or_unbounded_input_is_an_explicit_failure_without_effect(self) -> None:
        for data in (b'{"jsonrpc":"2.0","id":1,"id":2,"method":"initialize"}\n',
                     b"x" * (MAX_MESSAGE_BYTES + 1), b"not JSON\n"):
            result = self.server(data, expected=2)
            self.assertEqual(result[0]["error"]["code"], -32700)
        self.assertIsNone(self.fixture.marker_bytes())
        self.assertTrue(self.processes.finished_naturally())

    def test_observation_rejects_marker_symlinks_and_malformed_journals(self) -> None:
        external = self.root / "outside"
        external.write_bytes((NONCE + "\n").encode())
        (self.fixture.path / "effect.txt").symlink_to(external)
        with self.assertRaises(BoundedReadError):
            self.fixture.marker_bytes()
        journal = self.fixture.path / ("server-" + "0" * 32 + ".jsonl")
        journal.write_text('{"event":"write"}\n')
        with self.assertRaises(FixtureError):
            self.fixture.observations()

    def test_protocol_rejects_unknown_permission_like_methods_without_side_effect(self) -> None:
        protocol = Protocol(NONCE, "legacy", "normal")
        protocol.accept(initialize())
        action = protocol.accept(request(2, "permissions/approve", {"secret": "NOT_FOR_RESPONSE"}))
        self.assertIsNotNone(action.response)
        self.assertNotIn("NOT_FOR_RESPONSE", json.dumps(action.response))
        self.assertIsNone(action.effect)


if __name__ == "__main__":
    unittest.main()
