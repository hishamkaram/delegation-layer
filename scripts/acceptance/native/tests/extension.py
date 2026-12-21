"""Shared owned extension workspace and provider-specific native MCP events."""

from __future__ import annotations

from argparse import Namespace
from pathlib import Path
import tempfile
from types import SimpleNamespace
import unittest

from scripts.acceptance.directories.operations import DirectoryOwner
from scripts.acceptance.native import extensions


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


class ExtensionFixture(unittest.TestCase):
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
