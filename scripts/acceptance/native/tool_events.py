"""Root native progress selection shared by independent tool-effect oracles.

These are views of already validated, sealed task streams. The provider result
interpreter still owns lifecycle validity; no progress item can publish a task.
"""

from __future__ import annotations

from collections.abc import Mapping, Sequence


def codex_root_items(events: Sequence[Mapping[str, object]], session: str,
                     interactive: bool) -> tuple[Mapping[str, object], ...]:
    """Select completed items in the recorded root's active native turn."""
    result: list[Mapping[str, object]] = []
    thread_seen, active = False, False
    active_turn = ""
    for event in events:
        item: object = None
        if interactive:
            params = event.get("params")
            if not isinstance(params, dict) or params.get("threadId") != session:
                continue
            if event.get("method") == "turn/started":
                turn = params.get("turn")
                if isinstance(turn, dict) and isinstance(turn.get("id"), str):
                    active_turn = turn["id"]
            elif event.get("method") == "turn/completed":
                active_turn = ""
            elif (event.get("method") == "item/completed" and active_turn and
                  params.get("turnId") == active_turn):
                item = params.get("item")
        else:
            if event.get("type") == "thread.started":
                thread_seen = event.get("thread_id") == session
                active = False
            elif event.get("type") == "turn.started":
                active = thread_seen
            elif event.get("type") in {"turn.completed", "turn.failed"}:
                active = False
            elif event.get("type") == "item.completed" and active:
                item = event.get("item")
        if isinstance(item, dict):
            result.append(item)
    return tuple(result)


def claude_root_events(events: Sequence[Mapping[str, object]],
                       session: str) -> tuple[Mapping[str, object], ...]:
    """Exclude child messages even when they share the root conversation ID."""
    return tuple(event for event in events if event.get("session_id") == session and
                 event.get("parent_tool_use_id") is None)
