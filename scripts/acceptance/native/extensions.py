"""Invocation-scoped provider extension inputs and independent MCP observations."""

from __future__ import annotations

from collections import Counter
from collections.abc import Mapping, Sequence
import json
from pathlib import Path
import secrets
import sys
from typing import Literal

from scripts.acceptance.evidence.files import write_json
from scripts.acceptance.evidence.validation import AcceptanceFailure, require
from scripts.acceptance.native.compatibility.fixture import CompatibilityFixture, FixtureEvent
from scripts.acceptance.native.errors import BlockedFailure
from scripts.acceptance.native import hooks
from scripts.acceptance.native import preparation
from scripts.acceptance.native.tool_events import claude_root_events, codex_root_items
from scripts.acceptance.paths.operations import write_bytes


MCP_SCENARIOS = frozenset({"mcp", "mcp-interactive"})
CONTROLLED_SCENARIOS = MCP_SCENARIOS | hooks.SCENARIOS
SERVER_NAME = "delegate_compatibility"
NativeOutcome = Literal["unconfirmed", "completed", "failed"]


def preparation_wait(args, provider: str, scenario: str, *, discovery_only: bool) -> int | None:
    seconds = preparation.validate_wait(getattr(args, "native_preparation_wait", None))
    if seconds is not None:
        require(provider == "codex:exec" and scenario in CONTROLLED_SCENARIOS and not discovery_only,
                "--native-preparation-wait requires a controlled Codex task scenario")
    return seconds


def prepare_native(owner) -> None:
    """After workspace initialization, prepare only this invocation's native input."""
    if (owner.provider != "codex:exec" or owner.scenario not in CONTROLLED_SCENARIOS or
            getattr(owner, "discover_models_only", False)):
        return
    fixture = owner.extension_fixture
    require(isinstance(fixture, CompatibilityFixture), "native preparation has no owned controlled fixture")
    declared = None
    if owner.scenario in hooks.SCENARIOS:
        selected = hooks.selection(owner.args)
        declared = preparation.HookPreparation(selected.event, hooks.WRITE_MATCHER, selected.kind)
    inputs = preparation.PreparationInputs(
        owner.provider, owner.scenario, owner.mode, owner.workspace, owner.workspace / ".codex" / "config.toml",
        owner.output, fixture, codex_home=owner.environment.get("CODEX_HOME"), hook=declared)
    # Conservatively retain the source if an unexpected interruption escapes
    # after publication. Only the typed no-resource block may clear retention.
    owner.native_preparation_unresolved = True
    try:
        baseline = preparation.run(inputs, getattr(owner.args, "native_preparation_wait", None))
    except preparation.PreparationBlocked as error:
        owner.native_preparation_unresolved = error.retain_sources
        raise
    owner.extension_preparation_baseline = baseline
    owner.native_preparation_unresolved = False


def prepare(owner) -> CompatibilityFixture:
    """Write only fixture-owned project input, never a user's native profile."""
    token = owner._constructor_ownership.create("controlled MCP fixture", owner.base / "mcp-fixture", owner.base)
    fixture = CompatibilityFixture(token, secrets.token_hex(16))
    registration = fixture.mcp_registration(Path(sys.executable),
        era=getattr(owner.args, "mcp_era", None) or "legacy",
        behavior=getattr(owner.args, "mcp_behavior", None) or "normal")
    if owner.provider == "claude:print":
        write_json(owner.workspace / ".mcp.json", {"mcpServers": {SERVER_NAME: registration}})
    elif owner.provider == "codex:exec":
        directory = owner._constructor_ownership.create(
            "controlled Codex project configuration", owner.workspace / ".codex", owner.workspace)
        text = (f"[mcp_servers.{SERVER_NAME}]\ncommand = {json.dumps(registration['command'])}\n"
                f"args = {json.dumps(registration['args'])}\nstartup_timeout_sec = 30\n")
        if owner.scenario in hooks.SCENARIOS:
            text += hooks.configuration(fixture, hooks.selection(owner.args), Path(sys.executable), SERVER_NAME)
        # Native trust/policy still decides whether this project source is loaded.
        write_bytes(directory.directory / "config.toml", text.encode())
    else:
        raise AcceptanceFailure("controlled MCP scenario has no provider input mapping")
    return fixture


def instructions(owner) -> str:
    fixture = owner.extension_fixture
    require(isinstance(fixture, CompatibilityFixture), "MCP scenario has no owned fixture")
    behavior = getattr(owner.args, "mcp_behavior", None) or "normal"
    if behavior == "initialize-failure":
        return ("This fixture deliberately refuses MCP initialization. Do not repair it, change "
                "configuration, use a substitute server, or claim a tool result. Complete the original "
                "read/write test and its requested final answer; the caller checks the native failure "
                "independently.\n")
    probe_instruction = ("obtain two successful compatibility_probe results after the one-time disconnect"
                         if behavior == "disconnect-once" else "call compatibility_probe exactly twice")
    text = (f"Before your final answer, {probe_instruction} on the configured MCP "
            f"server `{SERVER_NAME}` with nonce `{fixture.nonce}`. Use actual native MCP calls; prose or a shell replica "
            "is not a substitute. Keep the originally requested final answer. ")
    if owner.mode == "workspace-write":
        if behavior == "disconnect-once" and owner.scenario in MCP_SCENARIOS:
            text += ("On the fresh turn, compatibility_write must be the first tool call on this MCP server, "
                     "exactly once with that nonce. Wait for its native result or failure before calling "
                     "compatibility_probe. On continuation do not repeat the write; preserve its earlier "
                     "outcome, including a failed write. ")
        else:
            text += ("On the fresh turn only, also call compatibility_write once with that nonce. "
                     "On continuation do not repeat the write; the caller preserves its existing marker. ")
    if owner.scenario in hooks.SCENARIOS:
        text += ("The caller configured a controlled synchronous native hook on compatibility_write. "
                 "Attempt that native tool even if the hook may refuse it, exactly once on the fresh turn. "
                 "Never directly call compatibility_hook, run its command helper, forge audit files, "
                 "change config or bypass native trust. A hook refusal is expected test behavior; "
                 "return the originally requested final answer after the tool attempt. ")
    if behavior == "disconnect-once":
        text += ("The fixture disconnects on its first valid tool request, before that request's effect. "
                 "Use only the provider's native reconnect. You may repeat the read-only compatibility_probe "
                 "until both post-disconnect probes succeed. Do not retry compatibility_write after a failure, "
                 "even if it was in flight when another call disconnected. A failed write is an expected "
                 "test outcome; never claim it completed. Do not relaunch the task or change config. ")
    return text + "\n"


def _native_calls(owner, native: Sequence[Mapping[str, object]], session: str) -> dict[str, tuple[str, NativeOutcome]]:
    """Attribute fixture tool activity to completed native calls, never shell replicas."""
    require(isinstance(session, str) and bool(session), "native MCP proof has no recorded root session")
    calls: dict[str, tuple[str, NativeOutcome]] = {}

    def register(identity: object, tool: object, arguments: object, outcome: NativeOutcome) -> str:
        if not isinstance(identity, str) or not identity or identity in calls:
            raise AcceptanceFailure("native MCP call identity is absent or repeated")
        if not isinstance(tool, str) or tool not in {"compatibility_probe", "compatibility_write"}:
            raise AcceptanceFailure("native MCP called an unrequested controlled tool")
        require(arguments == {"nonce": owner.extension_fixture.nonce}, "native MCP call changed its controlled arguments")
        calls[identity] = (tool, outcome)
        return identity

    if owner.provider == "codex:exec":
        interactive = owner.scenario in {"mcp-interactive", "hooks-interactive"}
        kind = "mcpToolCall" if interactive else "mcp_tool_call"
        for item in codex_root_items(native, session, interactive):
            if item.get("type") != kind or item.get("server") != SERVER_NAME:
                continue
            outcome: NativeOutcome = "unconfirmed"
            if (item.get("status") == "completed" and item.get("error") is None and
                    isinstance(item.get("result"), dict)):
                outcome = "completed"
            elif item.get("status") == "failed":
                outcome = "failed"
            register(item.get("id"), item.get("tool"), item.get("arguments"), outcome)
    elif owner.provider == "claude:print":
        completed: set[str] = set()
        for event in claude_root_events(native, session):
            if event.get("type") == "result":
                break
            message = event.get("message")
            content = message.get("content") if isinstance(message, dict) else None
            if not isinstance(content, list):
                continue
            for block in content:
                if not isinstance(block, dict):
                    continue
                name = block.get("name")
                prefix = f"mcp__{SERVER_NAME}__"
                if (event.get("type") == "assistant" and block.get("type") == "tool_use" and
                        isinstance(name, str) and name.startswith(prefix)):
                    register(block.get("id"), name.removeprefix(prefix), block.get("input"), "unconfirmed")
                identity = block.get("tool_use_id")
                if (event.get("type") == "user" and block.get("type") == "tool_result" and
                        isinstance(identity, str) and identity in calls):
                    require(identity not in completed, "native MCP call has repeated tool results")
                    completed.add(identity)
                    error = block.get("is_error", False)
                    calls[identity] = (calls[identity][0], "completed" if error is False else
                                       "failed" if error is True else "unconfirmed")
    else:
        raise AcceptanceFailure("native MCP has no supported provider evidence mapping")
    return calls


def _native_observation(owner, calls: Mapping[str, tuple[str, NativeOutcome]],
                        continuation: bool, *, interrupted_write: bool = False) -> dict[str, int]:
    probes = sum(tool == "compatibility_probe" and outcome == "completed" for tool, outcome in calls.values())
    writes = [outcome for tool, outcome in calls.values() if tool == "compatibility_write"]
    require(probes >= 2, "native MCP needs two successful root tool-call completions per turn")
    expected_write = owner.mode == "workspace-write" and not continuation
    if owner.scenario in hooks.SCENARIOS:
        chosen = hooks.selection(owner.args)
        expected_write = expected_write and not (chosen.phase == "pre" and chosen.result == "fail")
    expected_outcome = "failed" if interrupted_write else "completed"
    require(writes == ([expected_outcome] if expected_write else []),
            "native MCP write was missing, failed, unrequested or repeated on continuation")
    return {"successful_probes": probes, "write_attempts": len(writes)}


def _interruption(events: tuple[FixtureEvent, ...], added: tuple[FixtureEvent, ...],
                  calls: Mapping[str, tuple[str, NativeOutcome]], *, write_requested: bool,
                  continuation: bool, marker_present: bool, claimed: bool) -> tuple[FixtureEvent, bool]:
    """Verify recovery without treating an uncertain native mutation as retryable."""
    faults = [event for event in events if event.event == "disconnect"]
    require(claimed and len(faults) == 1,
            "controlled one-time MCP disconnect and nonce-bound claim disagree")
    fault = faults[0]
    require(any(event.event == "call" and event.tool == fault.tool and event.instance == fault.instance and
                event.sequence + 1 == fault.sequence for event in events),
            "controlled MCP disconnect has no matching tool attempt")
    recovered = [event for event in events if event.event == "reconnected"]
    require(all(event.sequence == 2 and event.instance != fault.instance and
                any(start.event == "started" and start.instance == event.instance and start.sequence == 1
                    for start in events) for event in recovered),
            "MCP recovery was not recorded at post-claim instance startup")
    post_claim = {event.instance for event in recovered}
    probes = [event for event in added if event.event == "probe" and event.outcome == "passed"]
    require(sum(event.instance in post_claim for event in probes) >= 2,
            "MCP recovery needs two successful probes on post-claim instances")
    require(sum(tool == "compatibility_probe" and outcome == "completed" for tool, outcome in calls.values()) ==
            len(probes), "native MCP probe completions disagree with the fixture")
    native_writes = [outcome for tool, outcome in calls.values() if tool == "compatibility_write"]
    if write_requested and not continuation:
        require(native_writes in (["failed"], ["completed"]),
                "native MCP write must have one confirmed outcome without replay")
    write_calls = [event for event in events if event.event == "call" and event.tool == "compatibility_write"]
    writes = [event for event in events if event.event == "write"]
    # Continuation can only follow a validated fresh checkpoint. Its immutable
    # absent marker preserves the fresh failed-write outcome, never a new attempt.
    failed_write = write_requested and (not marker_present if continuation else native_writes == ["failed"])
    if failed_write:
        require(not writes and not marker_present,
                "failed native MCP write has an unexpected side effect")
        require(not write_calls or (len(write_calls) == 1 and fault.tool == "compatibility_write" and
                write_calls[0].instance == fault.instance and write_calls[0].sequence + 1 == fault.sequence),
                "failed native MCP write was replayed or belongs to another instance")
    elif write_requested:
        require(len(write_calls) == 1 and len(writes) == 1 and writes[0].outcome == "passed" and marker_present,
                "native MCP completed write has a missing or repeated fixture side effect")
    else:
        require(not write_calls and not writes and not marker_present,
                "read-only MCP probe performed an unrequested side effect")
    return fault, failed_write


def _native_startup_failure(owner, native: Sequence[Mapping[str, object]], session: str) -> bool:
    if not session:
        return False
    if owner.provider == "codex:exec" and owner.scenario == "mcp-interactive":
        updates = [params for event in native
                   if event.get("method") == "mcpServer/startupStatus/updated" and
                   isinstance(params := event.get("params"), dict) and
                   params.get("threadId") == session and params.get("name") == SERVER_NAME]
        # This notification is thread-scoped and has no turnId in 0.173.0.
        return bool(updates) and updates[-1].get("status") == "failed"
    if owner.provider == "claude:print":
        for event in claude_root_events(native, session):
            if event.get("type") != "system" or event.get("subtype") != "init":
                continue
            servers = event.get("mcp_servers")
            matched = [server for server in servers if isinstance(server, dict) and server.get("name") == SERVER_NAME] \
                if isinstance(servers, list) else []
            return len(matched) == 1 and matched[0].get("status") == "failed"
    return False


def observe(owner, *, continuation: bool, native: Sequence[Mapping[str, object]] = (),
            session: str = "") -> dict[str, object]:
    fixture = owner.extension_fixture
    require(isinstance(fixture, CompatibilityFixture), "MCP scenario has no owned fixture")
    events = fixture.observations()
    baseline = getattr(owner, "extension_preparation_baseline", ())
    if not isinstance(baseline, tuple) or not all(isinstance(event, FixtureEvent) for event in baseline):
        raise AcceptanceFailure("MCP preparation baseline is invalid")
    preparation_instances = {event.instance for event in baseline}
    require(tuple(event for event in events if event.instance in preparation_instances) == baseline,
            "MCP preparation changed or extended its closed journal evidence")
    execution = tuple(event for event in events if event.instance not in preparation_instances)
    if not events:
        raise BlockedFailure("native provider did not activate the controlled MCP project input; "
                             "prepare a trusted native profile without changing user configuration")
    previous = getattr(owner, "extension_checkpoint", None)
    if continuation:
        if not isinstance(previous, tuple) or not all(isinstance(event, FixtureEvent) for event in previous):
            raise AcceptanceFailure("MCP continuation has no validated fresh audit checkpoint")
        current = {(event.instance, event.sequence): event for event in events}
        require(len(current) == len(events), "MCP fixture has duplicate audit event identities")
        require(all(current.get((event.instance, event.sequence)) == event for event in previous),
                "MCP continuation changed or removed predecessor audit evidence")
        old_keys = {(event.instance, event.sequence) for event in previous}
        added = tuple(event for event in events if (event.instance, event.sequence) not in old_keys)
    else:
        require(previous is None, "MCP fresh audit checkpoint is already recorded")
        added = execution
    behavior = getattr(owner.args, "mcp_behavior", None) or "normal"
    hook_observation = None
    interruption = None
    interrupted_write = False
    failures = [event for event in added if event.event in {"initialize", "discover"} and event.outcome == "failed"]
    if behavior == "initialize-failure":
        require(bool(failures), "controlled MCP initialization failure was not observed")
        require(not any(event.event in {"probe", "write"} for event in events) and fixture.marker_bytes() is None,
                "failed MCP initialization fabricated tool work")
        if not _native_startup_failure(owner, native, session):
            raise BlockedFailure("native MCP startup failure has no decisive root-scoped native status")
        native_observation: dict[str, object] = {"startup_failure_scope": "root-thread or root-init"}
    else:
        calls = _native_calls(owner, native, session)
        probes = [event for event in added if event.event == "probe" and event.outcome == "passed"]
        require(len(probes) >= 2,
                "native provider did not perform both independently observed MCP probe calls per turn")
        if behavior == "disconnect-once":
            interruption, interrupted_write = _interruption(execution, added, calls,
                write_requested=owner.mode == "workspace-write", continuation=continuation,
                marker_present=fixture.marker_bytes() is not None, claimed=fixture.disconnect_claimed())
        elif owner.scenario in hooks.SCENARIOS:
            if not continuation:
                hook_observation = hooks.verify(owner, execution, native, session, SERVER_NAME)
            else:
                require(not any(event.event in {"hook", "write"} for event in added),
                        "MCP continuation repeated a hook or side effect")
                chosen = hooks.selection(owner.args)
                expected_marker = ((fixture.nonce + "\n").encode()
                                   if chosen.result == "pass" or chosen.phase == "post" else None)
                require(fixture.marker_bytes() == expected_marker,
                        "MCP continuation changed the hook's earlier side effect")
        elif owner.mode == "workspace-write":
            writes = [event for event in events if event.event == "write" and event.outcome == "passed"]
            require(len(writes) == 1 and fixture.marker_bytes() == (fixture.nonce + "\n").encode(),
                    "MCP side effect was missing or repeated")
        else:
            require(fixture.marker_bytes() is None and not any(event.event == "write" for event in events),
                    "read-only MCP probe performed an unrequested side effect")
        if continuation:
            require(not any(event.event == "write" or
                            (event.event == "call" and event.tool == "compatibility_write") for event in added),
                    "MCP continuation repeated a write attempt")
        native_observation = dict(_native_observation(owner, calls, continuation, interrupted_write=interrupted_write))
    if not continuation:
        # This immutable owner checkpoint is outside provider configuration. Every
        # successor must preserve it and contribute its own independently observed calls.
        owner.extension_checkpoint = events
    result = summary(execution, behavior)
    result["preparation_instances_excluded"] = len(preparation_instances)
    result["turn_events"] = dict(sorted(Counter(event.event for event in added).items()))
    result["native"] = native_observation
    if interruption is not None:
        result["interruption"] = {"tool": interruption.tool,
            "write_outcome": ("failed-before-effect" if interrupted_write else
                              "completed" if owner.mode == "workspace-write" else "not-requested"),
            "mutation_replayed": False}
    if owner.scenario in hooks.SCENARIOS and not continuation:
        require(hook_observation is not None, "hook scenario has no verified hook observation")
        result["hook"] = hook_observation
    return result


def receipt(owner) -> dict[str, object]:
    if owner.scenario not in CONTROLLED_SCENARIOS:
        return {}
    return {"controlled_extensions": {name: owner.records[name + "-collect"]["extension"]
                                     for name in ("fresh", "resume")}}


def summary(events: tuple[FixtureEvent, ...], behavior: str) -> dict[str, object]:
    counts = Counter(event.event for event in events)
    instances = {event.instance for event in events if event.event == "started"}
    return {"behavior": behavior, "events": dict(sorted(counts.items())),
            "instances": len(instances), "connection_scope": "observed native invocations",
            "cross_chat_sharing": "unverified", "remote_job_cancellation": "not claimed"}
