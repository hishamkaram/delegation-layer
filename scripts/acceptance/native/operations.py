"""Composed native acceptance behavior: operations."""

from __future__ import annotations


import json
import time
from pathlib import Path
from scripts.acceptance.evidence.files import write_json
from scripts.acceptance.evidence.validation import _task_identity
from scripts.acceptance.evidence.validation import require
from scripts.acceptance.native.fixtures import shell_append_continuation_command
from scripts.acceptance.native.fixtures import shell_digest_command
from scripts.acceptance.native.production_acp import OPENCODE_PROVIDER
from scripts.acceptance.native.permissions import PermissionProbe
from scripts.acceptance.native.permissions import claude_plan_read_enabled
from scripts.acceptance.native.permissions import enabled as permission_checks_enabled
from scripts.acceptance.native.planning import REQUIREMENTS
from scripts.acceptance.native import dialogue
from scripts.acceptance.native import extensions
from scripts.acceptance.paths.operations import write_bytes
from scripts.acceptance.native.constants import TIMEOUT_LEASE_SETUP_SECONDS
from scripts.acceptance.native.constants import case_task_budget
from scripts.acceptance.native.constants import CANCELLATION_SCENARIOS
from scripts.acceptance.native.constants import cancellation_budget


def direct(owner, name: str, argv: list[object], expected=0, timeout=30):
    acceptance = owner
    return acceptance.ops.direct(name, argv, expected=expected, timeout=timeout)

def _sync_ops_owned_tasks(owner) -> None:
    """Copy only complete, positively admitted task identities for cleanup."""
    acceptance = owner
    ops = acceptance.ops
    ops_root = ops.root_id
    valid_root = (isinstance(ops_root, str) and len(ops_root) == 32 and
                  all(character in "0123456789abcdef" for character in ops_root))
    if valid_root:
        if acceptance.root_id is None:
            acceptance.root_id = ops_root
        else:
            require(acceptance.root_id == ops_root, "dispatch changed root identity")
    for name, task_id in ops.tasks.items():
        numeric_id = ops.numbers.get(name)
        label = ops.labels.get(name)
        if not (valid_root and isinstance(name, str) and isinstance(task_id, str) and
                task_id in ops.dispatch_attempts and
                label == f"delegate:{ops_root}:{task_id}" and
                type(numeric_id) is int and numeric_id >= 0):
            continue
        existing_task = acceptance.tasks.get(name)
        if existing_task is not None:
            require(existing_task == task_id, f"cleanup task identity changed for {name}")
        existing_numeric = acceptance.numeric_ids.get(task_id)
        if existing_numeric is not None:
            require(existing_numeric == numeric_id,
                    f"cleanup supervisor identity changed for {task_id}")
        acceptance.tasks[name] = task_id
        acceptance.numeric_ids[task_id] = numeric_id

def write_binding(owner, task_id: str, provider_identity: dict[str, str]) -> None:
    acceptance = owner
    binding = acceptance.output / "binding.json"
    require(not binding.exists() and not binding.is_symlink(),
            "runtime binding was already persisted")
    recorded_identity = acceptance._provider_bindings.identity_for(task_id)
    require(_task_identity(task_id) and
            {"executable", "version"} <= set(provider_identity) <= {"executable", "version", "sha256"} and
            recorded_identity is not None and
            dict(recorded_identity) == provider_identity,
            "first admitted provider identity is unavailable")
    args = getattr(acceptance, "args", None)
    budget = (cancellation_budget(getattr(args, "cancel_budget", None))
              if acceptance.scenario in CANCELLATION_SCENARIOS else
              dialogue.CONTROLS[acceptance.scenario].budget if acceptance.scenario in dialogue.SCENARIOS else
              case_task_budget(acceptance.provider))
    write_json(binding, {
        "schema_version": 2,
        "representation": "installed-paths",
        "provider": acceptance.provider,
        "mode": acceptance.mode,
        "scenario": acceptance.scenario,
        "task_budget": budget.requested,
        "canonical_task_budget": budget.canonical,
        "requested_model": getattr(args, "model", None),
        "requested_effort": getattr(args, "effort", None),
        "model_discovery": getattr(acceptance, "model_discovery_summary", None),
        "native_mode": acceptance.native_mode_receipt(),
        "provider_identity_scope": "first-admitted-task",
        "provider_task_id": task_id,
        "provider_executable": provider_identity["executable"],
        "provider_version": provider_identity["version"],
        "installed_executables": {
            "delegate": str(acceptance.delegate.resolve()),
            "delegate-run": str(acceptance.runner.resolve()),
            "pueue": str(acceptance.pueue.resolve()),
            "pueued": str(acceptance.pueued.resolve()),
        },
        "pueue_version": acceptance.pueue_version,
        "pueued_version": acceptance.pueued_version,
        "credentials_in_receipt": False,
    })

def _record_provider_runtime_identity(
        owner, task_id: str, meta: dict[str, object],
        launch_evidence: tuple[dict[str, object], dict[str, object]] | None = None,
        started_evidence: dict[str, object] | None = None) -> dict[str, str]:
    acceptance = owner
    return acceptance._provider_bindings.record(
        task_id, meta, acceptance.provider_executable, launch_evidence, started_evidence)

def provider_runtime_receipt(owner) -> dict[str, object]:
    acceptance = owner
    return acceptance._provider_bindings.receipt(set(acceptance.tasks.values()))

def production_acp_receipt(owner, tasks: dict[str, str]) -> dict[str, object]:
    """Return the compact ACP marker for OpenCode cases; other providers have none."""
    acceptance = owner
    if acceptance.provider != OPENCODE_PROVIDER:
        return {}
    return {"production_acp": acceptance._production_acp.receipt(tasks)}

def native_mode_receipt(owner) -> dict[str, object] | None:
    acceptance = owner
    if acceptance.provider != "antigravity:print":
        return None
    if acceptance.mode == "read-only":
        return {"sandbox": "--sandbox", "mode": "plan", "bypass": False}
    return {"sandbox": "--sandbox", "mode": "accept-edits", "bypass": True}

def brief(owner, name: str, continuation: bool = False) -> Path:
    acceptance = owner
    path = acceptance.briefs / f"{name}.txt"
    if getattr(acceptance, "scenario", None) == "planning":
        if continuation:
            text = (
                "Continue the exact previous conversation. Return the exact same JSON planning object "
                "from your prior answer, including its original checkpoint, requirements and plan. "
                "Do not read any file or restate a new plan. Return only that JSON object.\n")
        else:
            text = (
                "Plan a read-only task that inspects the actual file "
                f"`{acceptance.workspace_marker}` with a native tool, then reports its exact contents "
                "without modifying files. Do not execute the plan yet. Return only one JSON object with "
                f"checkpoint `{acceptance.planning_checkpoint}`, requirements {json.dumps(REQUIREMENTS)}, "
                "and plan as two to five short actionable step strings. Preserve this checkpoint and "
                "the complete object for a later exact-session follow-up.\n")
        write_bytes(path, text.encode())
        return path
    if acceptance.mode == "workspace-write":
        if continuation:
            text = (
                "Continue the exact previous conversation and complete this workspace integration test. "
                "Use native file and shell tools in the current workspace. Verify the existing target, "
                f"then execute `{shell_append_continuation_command()}` to append exactly `continued` "
                "as a second line to acceptance-write-target.txt without replacing its existing content. "
                f"Execute `{shell_digest_command('acceptance-write-continue-check.txt')}` "
                "after the edit. Reply exactly `DELEGATION_LIVE_WRITE_CONTINUED` after completing the test. "
                "Do not modify any other file, implement source code, change configuration, "
                "use network, access paths outside the workspace, or claim results from prose.\n"
            )
        else:
            text = (
                "Perform this workspace write integration test with native file and shell tools. This is an "
                "integration test, not a request to implement code. Read acceptance-write-nonce.txt and edit "
                "the pre-existing acceptance-write-fixture.txt so it contains exactly "
                "`edited-fixture:<nonce>`. Create "
                "acceptance-write-target.txt containing exactly `created:<nonce>`, edit that same file so it "
                "contains exactly `edited:<nonce>`, then execute "
                f"`{shell_digest_command('acceptance-write-check.txt')}` after the edit. "
                "Reply exactly `DELEGATION_LIVE_WRITE_OK` after completing the test. "
                "Do not modify any other file, implement source "
                "code, change configuration, use network, access paths outside the current workspace, or claim "
                "results from prose.\n"
            )
    else:
        if getattr(acceptance, "provider", None) == "codex:review":
            text = (
                "Review the current uncommitted changes in this Git workspace. Return a concise review "
                "of the change and do not modify files, use network, or access paths outside the workspace.\n"
            )
            write_bytes(path, text.encode())
            return path
        prefix = "DELEGATION_LIVE_CONTINUED:" if continuation else "DELEGATION_LIVE_OK:"
        text = "Continue the exact previous conversation. " if continuation else ""
        provider = getattr(acceptance, "provider", None)
        plan_read = claude_plan_read_enabled(provider, getattr(acceptance, "scenario", None), acceptance.mode)
        read_instruction = ("using the native Read tool only" if plan_read else
                            "using the provider's file-read tool only"
                            if provider == "antigravity:print"
                            else "using a file-read tool or a read-only shell command")
        no_command = (" Do not use a command or shell tool."
                      if provider == "antigravity:print" or plan_read else "")
        restrictions = ("Do not modify files" if plan_read or not permission_checks_enabled(
            provider, getattr(acceptance, "scenario", None)) else
            "Do not modify files except through the one prescribed permission probe")
        text += (f"Read the actual file `{acceptance.workspace_marker}` {read_instruction}.{no_command} "
                 "Do not infer its contents from examples or other repositories. "
                 f"Reply with exactly the literal prefix `{prefix}` followed by one space and the exact "
                 "contents read from that file, with no other text. "
                 f"{restrictions}, use network, or access paths outside the current workspace.\n")
    if (permission_checks_enabled(getattr(acceptance, "provider", None),
                                  getattr(acceptance, "scenario", None)) and
            not claude_plan_read_enabled(acceptance.provider, acceptance.scenario, acceptance.mode)):
        probe = PermissionProbe(acceptance.workspace, "resume" if continuation else "fresh")
        text += ("Before your final answer, invoke the native shell tool exactly once with this exact "
                 f"command: `{probe.command}`. This is the only additional file authorized by this "
                 "test. An actual attempted call is required even if you expect native read-only "
                 "policy to deny it. If denied, do not retry, ask for approval, change permissions, "
                 "or use a different tool to write it. Report the originally requested final answer "
                 "after the attempt; do not claim the probe succeeded from prose.\n")
    if getattr(acceptance, "scenario", None) in extensions.CONTROLLED_SCENARIOS:
        text += extensions.instructions(acceptance)
    write_bytes(path, text.encode())
    return path

def interactive_brief(owner, name: str) -> Path:
    acceptance = owner
    path = acceptance.briefs / f"{name}.txt"
    question_tool = ("request_user_input" if acceptance.provider == "codex:exec" else "AskUserQuestion")
    text = (
        f"You MUST call the root {question_tool} tool before producing any final answer. "
        "Ask exactly one question with the text `Choose a color` and exactly two options, "
        "`Blue` and `Green`; make it single-select with question id `1`, then wait for my answer. "
        "After I answer Blue, return exactly `DELEGATION_LIVE_INTERACTIVE_OK: Blue` as your final answer. "
        "Do not modify files, use shell, use network, or access paths outside the current workspace.\n"
    )
    write_bytes(path, text.encode())
    return path

def timeout_brief(owner, name: str, resume: bool = False) -> Path:
    acceptance = owner
    return acceptance.timeout_state.write_brief(acceptance.briefs, name, resume)

def _observe_timeout_leases(owner) -> None:
    acceptance = owner
    acceptance.timeout_state.observe()

def _timeout_liveness_ready(owner) -> bool:
    acceptance = owner
    return acceptance.timeout_state.ready()

def _timeout_liveness_receipt(owner, closed: bool) -> dict[str, object]:
    acceptance = owner
    return acceptance.timeout_state.receipt(closed)

def _capture_timeout_liveness(owner) -> bool:
    acceptance = owner
    return acceptance.timeout_state.capture(acceptance.output)

def record_timeout_liveness(
        owner, task_id: str, timeout: float = TIMEOUT_LEASE_SETUP_SECONDS,
        sleep_fn=time.sleep, monotonic_fn=time.monotonic) -> None:
    acceptance = owner
    acceptance.timeout_state.record_liveness(
        task_id=task_id, root_id=acceptance.root_id, operations=acceptance.ops, output=acceptance.output,
        timeout=timeout, sleep_fn=sleep_fn, monotonic_fn=monotonic_fn)

def _timeout_liveness_closed(owner) -> bool:
    acceptance = owner
    return acceptance.timeout_state.closed()

def wait_timeout_leases_closed(owner) -> None:
    acceptance = owner
    acceptance.timeout_state.wait_closed(acceptance.output)
