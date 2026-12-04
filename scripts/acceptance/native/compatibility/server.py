"""Finite-observation MCP stdio fixture, started by the selected provider.

Wire references: MCP 2025-11-25 lifecycle/tools and 2026-07-28 stdio/discover.
Legacy mode rejects modern discovery and requires initialize before legacy work.
Modern mode advertises per-request-metadata support; the modes must not be conflated in
compatibility evidence. EOF closes this helper; Delegate owns task cancellation.
"""

from __future__ import annotations

import argparse
from dataclasses import dataclass
import json
from pathlib import Path
import sys
from typing import BinaryIO

if __package__ in (None, ""):
    sys.path.insert(0, str(Path(__file__).resolve().parents[4]))

from scripts.acceptance.native.compatibility.fixture import (
    Behavior, Era, FixtureError, MAX_EVENTS, MAX_MESSAGE_BYTES, nonce_text, object_record, parse_record,
)
from scripts.acceptance.native.compatibility.journal import Journal


LEGACY_VERSION = "2025-11-25"
MODERN_VERSION = "2026-07-28"


def _server_info() -> dict[str, object]:
    return {"name": "delegate-compatibility-fixture", "version": "1"}


def _result(identifier: str | int, result: dict[str, object]) -> dict[str, object]:
    return {"jsonrpc": "2.0", "id": identifier, "result": result}


def _error(identifier: str | int | None, code: int, message: str) -> dict[str, object]:
    return {"jsonrpc": "2.0", "id": identifier, "error": {"code": code, "message": message}}


def _tool_result(text: str, *, failed: bool = False) -> dict[str, object]:
    return {"resultType": "complete", "content": [{"type": "text", "text": text}], "isError": failed}


def _tools() -> list[dict[str, object]]:
    nonce = {"type": "string", "pattern": "^[0-9a-f]{32}$"}
    return [
        {"name": "compatibility_probe", "description": "Return the controlled fixture nonce.",
         "annotations": {"readOnlyHint": True, "openWorldHint": False},
         "inputSchema": {"type": "object", "properties": {"nonce": nonce},
                         "required": ["nonce"], "additionalProperties": False}},
        {"name": "compatibility_write", "description": "Create the controlled nonce side-effect marker once.",
         "annotations": {"readOnlyHint": False, "destructiveHint": False, "openWorldHint": False},
         "inputSchema": {"type": "object", "properties": {"nonce": nonce},
                         "required": ["nonce"], "additionalProperties": False}},
        {"name": "compatibility_hook", "description": "Controlled synchronous hook pass/failure.",
         "annotations": {"readOnlyHint": True, "openWorldHint": False},
         "inputSchema": {"type": "object", "properties": {
             "nonce": nonce, "phase": {"enum": ["pre", "post"]}, "fail": {"type": "boolean"}},
             "required": ["nonce", "phase", "fail"], "additionalProperties": False}},
    ]


@dataclass(frozen=True)
class Action:
    response: dict[str, object] | None
    effect: str | None = None
    tool: str | None = None
    phase: str | None = None
    failed: bool = False
    close: bool = False


class Protocol:
    """One connection's pure protocol state; the stdio edge applies effects."""

    def __init__(self, nonce: str, era: Era, behavior: Behavior) -> None:
        nonce_text(nonce)
        if era not in ("legacy", "modern") or behavior not in (
                "normal", "initialize-failure", "disconnect-once"):
            raise FixtureError("unsupported controlled MCP behavior")
        self.nonce, self.era, self.behavior = nonce, era, behavior
        self.initialized = False
        self.seen_request = False

    def accept(self, record: dict[str, object]) -> Action:
        identifier, method = record.get("id"), record.get("method")
        if (record.get("jsonrpc") != "2.0" or not isinstance(method, str) or len(method) > 128 or
                isinstance(identifier, bool) or (identifier is not None and not isinstance(identifier, (int, str)))):
            return Action(_error(None, -32600, "Invalid controlled fixture request"))
        if isinstance(identifier, str) and len(identifier) > 128:
            return Action(_error(None, -32600, "Invalid controlled fixture request id"))
        if "id" in record and identifier is None:
            return Action(_error(None, -32600, "Invalid controlled fixture request id"))
        if identifier is None:
            return self._notification(method)
        try:
            params = object_record(record.get("params", {}))
        except FixtureError:
            return Action(_error(identifier, -32602, "Invalid controlled request parameters"))
        if method == "ping":
            return Action(_result(identifier, {}))
        if self.era == "legacy" and method == "server/discover":
            # Dual-era clients probe before the legacy initialize handshake.
            # Reject the modern method without admitting tools or closing stdio.
            return Action(_error(identifier, -32601, "Controlled fixture method not found"),
                          effect="discovery-rejected", failed=True)
        first = not self.seen_request
        self.seen_request = True
        if first and self.era == "legacy" and method != "initialize":
            return Action(_error(identifier, -32002, "initialize must be the first request"),
                          effect="protocol-error", failed=True, close=True)
        if method == "server/discover" and self.era == "modern":
            if self.behavior == "initialize-failure":
                return Action(_error(identifier, -32603, "Controlled discovery failure"),
                              effect="discover", failed=True)
            self.initialized = True
            return Action(_result(identifier, {
                "resultType": "complete", "supportedVersions": [MODERN_VERSION],
                "capabilities": {"tools": {}},
                "_meta": {"io.modelcontextprotocol/serverInfo": _server_info()},
                "ttlMs": 0, "cacheScope": "private",
            }), effect="discover")
        if method == "initialize":
            if self.behavior == "initialize-failure":
                return Action(_error(identifier, -32603, "Controlled initialization failure"),
                              effect="initialize", failed=True)
            version = params.get("protocolVersion")
            if not isinstance(version, str) or not version or len(version) > 64:
                return Action(_error(identifier, -32602, "Invalid initialize protocol version"))
            self.initialized = True
            return Action(_result(identifier, {"protocolVersion": LEGACY_VERSION,
                          "capabilities": {"tools": {}}, "serverInfo": _server_info()}), effect="initialize")
        if self.era == "modern":
            metadata = params.get("_meta")
            if isinstance(metadata, dict) and metadata.get("io.modelcontextprotocol/protocolVersion") == MODERN_VERSION:
                self.initialized = True
        if not self.initialized:
            return Action(_error(identifier, -32002, "Server is not initialized"))
        if method == "tools/list":
            return Action(_result(identifier, {"resultType": "complete", "tools": _tools()}), effect="list")
        if method == "tools/call":
            return self._call(identifier, params)
        return Action(_error(identifier, -32601, "Controlled fixture method not found"))

    def _notification(self, method: str) -> Action:
        if method == "notifications/initialized" and self.initialized:
            return Action(None, effect="initialized")
        return Action(None)

    def _call(self, identifier: str | int, params: dict[str, object]) -> Action:
        name = params.get("name")
        if not isinstance(name, str):
            return Action(_error(identifier, -32602, "Invalid controlled fixture tool name"))
        try:
            arguments = object_record(params.get("arguments", {}))
        except FixtureError:
            return Action(_error(identifier, -32602, "Invalid controlled tool arguments"),
                          tool=name if name in ("compatibility_probe", "compatibility_write", "compatibility_hook") else None)
        if arguments.get("nonce") != self.nonce:
            return Action(_error(identifier, -32602, "Controlled fixture nonce mismatch"),
                          tool=name if name in ("compatibility_probe", "compatibility_write", "compatibility_hook") else None)
        if name in ("compatibility_probe", "compatibility_write"):
            if set(arguments) != {"nonce"}:
                return Action(_error(identifier, -32602, "Invalid controlled tool arguments"), tool=name)
            return Action(_result(identifier, _tool_result(self.nonce)),
                          effect="probe" if name == "compatibility_probe" else "write", tool=name)
        if name == "compatibility_hook":
            phase, fail = arguments.get("phase"), arguments.get("fail")
            if (set(arguments) != {"nonce", "phase", "fail"} or
                    not isinstance(phase, str) or phase not in ("pre", "post") or not isinstance(fail, bool)):
                return Action(_error(identifier, -32602, "Invalid controlled hook arguments"), tool=name)
            return Action(_result(identifier, _tool_result(
                "Controlled hook failure" if fail else '{"continue":true}', failed=fail)),
                effect="hook", tool=name, phase=phase, failed=fail)
        return Action(_error(identifier, -32602, "Unknown controlled fixture tool"))


def _write(output: BinaryIO, record: dict[str, object]) -> None:
    output.write((json.dumps(record, separators=(",", ":")) + "\n").encode())
    output.flush()


def serve(source: BinaryIO, output: BinaryIO, protocol: Protocol, journal: Journal) -> int:
    # Read once before publishing startup: an already-serving parallel instance
    # cannot later become evidence of recovery from another instance's fault.
    reconnected = protocol.behavior == "disconnect-once" and journal.disconnect_claimed()
    journal.record("started")
    if reconnected:
        journal.record("reconnected")
    for _ in range(MAX_EVENTS - 2):
        line = source.readline(MAX_MESSAGE_BYTES + 1)
        if not line:
            journal.record("eof")
            return 0
        if len(line) > MAX_MESSAGE_BYTES or not line.endswith(b"\n"):
            _write(output, _error(None, -32700, "Invalid bounded fixture message"))
            journal.record("protocol-error", outcome="failed")
            return 2
        try:
            action = protocol.accept(parse_record(line))
        except (FixtureError, ValueError, UnicodeError):
            _write(output, _error(None, -32700, "Invalid bounded fixture JSON"))
            journal.record("protocol-error", outcome="failed")
            return 2
        if action.tool is not None:
            journal.record("call", tool=action.tool)
        if (protocol.behavior == "disconnect-once" and action.effect in ("probe", "write", "hook") and
                journal.create_once("disconnect.claim")):
            journal.record("disconnect", tool=action.tool)
            return 0
        response = action.response
        if action.effect == "write" and not journal.create_once("effect.txt"):
            if response is None:
                raise FixtureError("controlled write requires a response")
            response = dict(response)
            response.pop("result", None)
            response["error"] = {"code": -32602, "message": "Controlled side effect already exists"}
            journal.record("write", tool=action.tool, outcome="failed")
        elif action.effect is not None:
            journal.record(action.effect, tool=action.tool, phase=action.phase,
                           outcome="failed" if action.failed else "passed")
        if response is not None:
            _write(output, response)
        if action.close:
            return 2
    raise FixtureError("controlled fixture exceeded its request bound")


def main(argv: list[str] | None = None) -> int:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--state", required=True, type=Path)
    parser.add_argument("--nonce", required=True)
    parser.add_argument("--era", choices=("legacy", "modern"), default="legacy")
    parser.add_argument("--behavior", choices=("normal", "initialize-failure", "disconnect-once"), default="normal")
    args = parser.parse_args(argv)
    try:
        with Journal(args.state, args.nonce, "server") as journal:
            return serve(sys.stdin.buffer, sys.stdout.buffer,
                         Protocol(args.nonce, args.era, args.behavior), journal)
    except (FixtureError, OSError):
        print("Controlled MCP fixture failed; inspect bounded fixture observations.", file=sys.stderr)
        return 2


if __name__ == "__main__":
    raise SystemExit(main())
