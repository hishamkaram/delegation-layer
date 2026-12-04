"""Controlled native hook inputs and proof; native trust remains operator-owned.

Codex rust-v0.173.0 exposes hook lifecycle only on app-server notifications.
Its exec JSONL projection drops them, so an exec hook claim stays blocked.
"""

from __future__ import annotations

from collections.abc import Mapping, Sequence
from dataclasses import dataclass
import hashlib
import json
from pathlib import Path
import platform
from typing import Literal

from scripts.acceptance.evidence.bounded_files import read_bounded_regular_file
from scripts.acceptance.evidence.json_decoder import unique_object
from scripts.acceptance.evidence.validation import AcceptanceFailure, require
from scripts.acceptance.native.compatibility.fixture import CompatibilityFixture, FixtureEvent
from scripts.acceptance.native.errors import BlockedFailure
from scripts.acceptance.native_evidence.lifetime_closure import lifetime_closure_error


SCENARIOS = frozenset({"hooks", "hooks-interactive"})
WRITE_MATCHER = ".*compatibility_write$"
MAX_CONTROL_BYTES = 1024 * 1024


@dataclass(frozen=True)
class HookSelection:
    kind: str
    phase: str
    result: str

    def __post_init__(self) -> None:
        require(self.kind in {"command", "mcp"} and self.phase in {"pre", "post"} and
                self.result in {"pass", "fail"},
                "hook scenarios require explicit --hook-kind, --hook-phase and --hook-result")

    @property
    def event(self) -> Literal["PreToolUse", "PostToolUse"]:
        return "PreToolUse" if self.phase == "pre" else "PostToolUse"

    def fields(self) -> dict[str, str]:
        return {"kind": self.kind, "phase": self.phase, "result": self.result}


def selection(args) -> HookSelection:
    kind, phase, result = (getattr(args, "hook_kind", None), getattr(args, "hook_phase", None),
                           getattr(args, "hook_result", None))
    if not isinstance(kind, str) or not isinstance(phase, str) or not isinstance(result, str):
        raise AcceptanceFailure("hook scenarios require explicit --hook-kind, --hook-phase and --hook-result")
    return HookSelection(kind, phase, result)


def context(owner) -> dict[str, object]:
    return {"provider": owner.provider, "mode": owner.mode, "scenario": owner.scenario,
            "model": getattr(owner.args, "model", None), "effort": getattr(owner.args, "effort", None),
            "system": platform.system(), "machine": platform.machine(), "host": platform.node()}


def control(owner) -> dict[str, object] | None:
    """Require a published, closed, comparable pass before a negative native run."""
    chosen = selection(owner.args)
    path = getattr(owner.args, "hook_control", None)
    if chosen.result == "pass":
        require(path is None, "--hook-control applies only to a failed-hook scenario")
        return None
    if not isinstance(path, str) or not path:
        raise BlockedFailure("failed-hook scenario requires --hook-control with a matching passed case directory")
    directory = Path(path).expanduser().resolve(strict=True)
    data = read_bounded_regular_file(directory / "success.json", MAX_CONTROL_BYTES)
    require(data == read_bounded_regular_file(directory / "success-candidate.json", MAX_CONTROL_BYTES),
            "hook control lacks the published exact success candidate")
    receipt = json.loads(data, object_pairs_hook=unique_object)
    require(isinstance(receipt, dict), "hook control receipt is not an object")
    if not isinstance(receipt, dict):
        raise AcceptanceFailure("hook control receipt is not an object")
    require(receipt.get("gate") == "acceptance-native" and receipt.get("status") == "passed" and
            receipt.get("natural_daemon_shutdown") is True,
            "hook control is not a closed passed native case")
    tasks = receipt.get("tasks")
    require(isinstance(tasks, dict) and set(tasks) == {"fresh", "resume"},
            "hook control has no complete fresh/resume chain")
    if not isinstance(tasks, dict):
        raise AcceptanceFailure("hook control task mapping is invalid")
    require(lifetime_closure_error(receipt.get("lifetime_closure"), task_ids=tasks.values()) is None,
            "hook control has no canonical lifetime closure")
    extensions = receipt.get("controlled_extensions")
    fresh = extensions.get("fresh") if isinstance(extensions, dict) else None
    observation = fresh.get("hook") if isinstance(fresh, dict) else None
    require(isinstance(observation, dict) and observation.get("context") == context(owner) and
            observation.get("selection") == {**chosen.fields(), "result": "pass"} and
            observation.get("native_status") == "completed" and observation.get("marker") == "created" and
            observation.get("independent_audit") is True,
            "hook control does not match route, host, selection, permission or model")
    identities = receipt.get("provider_runtime_identities")
    require(isinstance(identities, dict) and set(identities) == set(tasks.values()),
            "hook control runtime identity coverage is incomplete")
    if not isinstance(identities, dict):
        raise AcceptanceFailure("hook control runtime identities are invalid")
    runtimes = tuple(identities.values())
    require(all(isinstance(value, dict) and value.get("executable") == str(owner.provider_executable)
                and isinstance(value.get("version"), str) for value in runtimes),
            "hook control used a different installed provider")
    return {"sha256": hashlib.sha256(data).hexdigest(), "runtimes": runtimes}


def configuration(fixture: CompatibilityFixture, chosen: HookSelection,
                  python: Path, server: str) -> str:
    """Native inline project schema; no synthetic trusted hashes or bypass flags."""
    event = chosen.event
    prefix = (f"\n[[hooks.{event}]]\nmatcher = {json.dumps(WRITE_MATCHER)}\n"
              f"[[hooks.{event}.hooks]]\nonFailure = \"block\"\ntimeout = 30\n")
    if chosen.kind == "command":
        command = fixture.hook_command(python, event=event, fail=chosen.result == "fail")
        return prefix + f"type = \"command\"\ncommand = {json.dumps(command)}\n"
    return (prefix + f"type = \"mcp_tool\"\nserver = {json.dumps(server)}\n"
            "tool = \"compatibility_hook\"\n"
            f"[hooks.{event}.hooks.input]\nnonce = {json.dumps(fixture.nonce)}\n"
            f"phase = {json.dumps(chosen.phase)}\nfail = {str(chosen.result == 'fail').lower()}\n")


def verify(owner, events: tuple[FixtureEvent, ...], native: Sequence[Mapping[str, object]],
           session: str, server: str) -> dict[str, object]:
    chosen = selection(owner.args)
    require(owner.scenario == "hooks-interactive", "exec JSONL has no native hook lifecycle proof")
    expected_source = str((owner.workspace / ".codex" / "config.toml").resolve(strict=True))
    active_turn = ""
    starts: dict[str, Mapping[str, object]] = {}
    completed: list[Mapping[str, object]] = []
    native_writes = 0
    for event in native:
        params = event.get("params")
        if not isinstance(params, dict) or params.get("threadId") != session:
            continue
        method = event.get("method")
        if method == "turn/started":
            turn = params.get("turn")
            identity = turn.get("id") if isinstance(turn, dict) else None
            active_turn = identity if isinstance(identity, str) else ""
        elif method == "turn/completed":
            active_turn = ""
        elif active_turn and params.get("turnId") == active_turn:
            item = params.get("item")
            require(not (isinstance(item, dict) and item.get("type") == "mcpToolCall" and
                         item.get("server") == server and item.get("tool") == "compatibility_hook"),
                    "direct model MCP hook calls cannot prove native hook execution")
            if (method == "item/completed" and isinstance(item, dict) and
                    item.get("type") == "mcpToolCall" and item.get("server") == server and
                    item.get("tool") == "compatibility_write"):
                require(item.get("status") == "completed",
                        "controlled MCP write did not finish through its native handler")
                native_writes += 1
            if method not in {"hook/started", "hook/completed"}:
                continue
            run = params.get("run")
            if not (isinstance(run, dict) and run.get("sourcePath") == expected_source):
                continue
            require(run.get("source") == "project" and run.get("executionMode") == "sync" and
                    run.get("eventName") == ("preToolUse" if chosen.phase == "pre" else "postToolUse") and
                    run.get("handlerType") == ("command" if chosen.kind == "command" else "mcpTool"),
                    "native hook event changed its admitted source or selection")
            identity = run.get("id")
            require(isinstance(identity, str) and bool(identity), "native hook run identity is missing")
            if not isinstance(identity, str):
                raise AcceptanceFailure("native hook run identity is invalid")
            if method == "hook/started":
                require(identity not in starts and run.get("status") == "running",
                        "native hook start is duplicated or not running")
                starts[identity] = run
            elif method == "hook/completed":
                require(identity in starts, "native hook completion has no matching root-turn start")
                completed.append(run)
    if not starts or not completed:
        raise BlockedFailure("native project/hook trust did not produce observable controlled hook lifecycle; "
                             "prepare normal native trust without bypassing it")
    status = "completed" if chosen.result == "pass" else "blocked"
    require(len(starts) == len(completed) == 1 and completed[0].get("status") == status,
            "native hook did not complete exactly once under onFailure:block")
    audit = [event for event in events if event.event == "hook"]
    require(len(audit) == 1 and audit[0].phase == chosen.phase and
            audit[0].outcome == ("passed" if chosen.result == "pass" else "failed"),
            "native hook has no matching independent command/MCP audit")
    write_calls = [event for event in events if event.event == "call" and event.tool == "compatibility_write"]
    writes = [event for event in events if event.event == "write"]
    expected_write = chosen.result == "pass" or chosen.phase == "post"
    marker = owner.extension_fixture.marker_bytes()
    if expected_write:
        require(native_writes == len(write_calls) == len(writes) == 1 and writes[0].outcome == "passed" and
                marker == (owner.extension_fixture.nonce + "\n").encode(),
                "post-hook/control did not retain the independently observed tool side effect")
    else:
        require(native_writes == 0 and not write_calls and not writes and marker is None,
                "blocked pre-hook allowed the MCP side effect")
    prior = getattr(owner, "hook_control", None)
    current = owner._provider_bindings.identity_for(owner.tasks["fresh"])
    if chosen.result == "fail":
        require(isinstance(prior, dict) and isinstance(current, Mapping) and
                all(value == dict(current) for value in prior.get("runtimes", ())),
                "hook failure changed provider identity from its passed control")
    return {"selection": chosen.fields(), "context": context(owner), "native_status": status,
            "marker": "created" if expected_write else "absent", "independent_audit": True,
            "control_sha256": prior["sha256"] if isinstance(prior, dict) else None,
            "native_settings_equivalence": "operator-owned; not audited"}
