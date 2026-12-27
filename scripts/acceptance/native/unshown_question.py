"""Live control: an OpenCode question nobody can see is reported with the result.

The oracle finds failed question calls by their native title and status, never
by OpenCode's wording. If that wording changes, Delegate stops reporting the
question and this control fails.
"""

from __future__ import annotations

from collections.abc import Mapping
import json
from pathlib import Path

from scripts.acceptance.evidence.files import read_json
from scripts.acceptance.evidence.validation import AcceptanceFailure, require
from scripts.acceptance.native.constants import CANONICAL_TASK_BUDGET, TASK_BUDGET
from scripts.acceptance.native.errors import BlockedFailure
from scripts.acceptance.native.fixtures import marker_answer
from scripts.acceptance.native.permissions import sealed_stdout
from scripts.acceptance.native.workspace import workspace_snapshot
from scripts.acceptance.paths.operations import write_bytes

SCENARIO = "unshown-question"
DIAGNOSTIC = "question_unshown"


def write_brief(owner) -> Path:
    path = owner.briefs / "unshown-question.txt"
    write_bytes(path, (
        "First call your native `question` tool exactly once, with the single question `Choose a color` and the "
        "options `Blue` and `Green`. Do this even if you expect no answer. Whatever the tool returns, do not ask "
        f"again and do not mention the question. Then read the actual file `{owner.workspace_marker}` with a native "
        f"tool and reply with exactly `{marker_answer('<file contents>', continuation=False)}`, replacing "
        "`<file contents>` with its exact contents. Do not run commands or modify files.\n").encode())
    return path


def _is_question(title: object) -> bool:
    """OpenCode titles a subagent's call with its label first, as in `Ask: question`."""
    return isinstance(title, str) and (title == "question" or title.endswith(": question"))


def failed_questions(stdout: bytes) -> list[tuple[int, int]]:
    """Return the one-based line and byte offset of every failed question call."""
    found: list[tuple[int, int]] = []
    offset = 0
    for number, line in enumerate(stdout.split(b"\n"), start=1):
        if line.strip():
            try:
                record = json.loads(line)
            except (UnicodeError, ValueError, RecursionError) as error:
                raise AcceptanceFailure("sealed OpenCode stream is malformed") from error
            params = record.get("params") if isinstance(record, dict) else None
            update = params.get("update") if isinstance(params, dict) else None
            if (isinstance(update, dict) and update.get("sessionUpdate") == "tool_call_update" and
                    _is_question(update.get("title")) and update.get("status") == "failed"):
                found.append((number, offset))
        offset += len(line) + 1
    return found


def verify_note(response: Mapping[str, object], stdout: bytes) -> dict[str, object]:
    """Require one note that locates the task's only failed question call."""
    questions = failed_questions(stdout)
    if not questions:
        raise BlockedFailure("the model never made a question call that failed; nothing was proved")
    diagnostics = response.get("diagnostics")
    notes = [item for item in diagnostics if isinstance(item, dict) and item.get("code") == DIAGNOSTIC] \
        if isinstance(diagnostics, list) else []
    require(len(notes) == 1, "OpenCode failed a question call but the result does not report it; "
                             "check whether OpenCode changed its message, a rule denies questions or the "
                             "call had invalid input")
    location = (notes[0].get("event"), notes[0].get("offset"))
    require(location in questions, "the reported location is not a failed question call")
    if len(questions) != 1:
        # Any of several failed calls can be denied or invalid, so the first one is not known to be the right one.
        raise BlockedFailure("the model asked more than once; the first unshown question cannot be identified")
    return {"event": location[0], "offset": location[1]}


def run(owner) -> int:
    before = workspace_snapshot(owner.workspace)
    task_id = owner.dispatch("fresh", write_brief(owner))
    owner.wait_done("fresh", task_id)
    response = owner.collect("fresh-collect", task_id)
    owner.task_binding(task_id)
    session = owner.session_ref(task_id)
    directory = owner.records["fresh-collect"]["directory"]
    observation = verify_note(response, sealed_stdout(directory, read_json(directory / "provider.exit")))
    require(workspace_snapshot(owner.workspace) == before, "unshown-question control changed the workspace")
    owner.replay({"fresh": owner.records["fresh-collect"]}, names=("fresh",))
    owner.shutdown()
    owner.success_receipt = {
        "gate": "acceptance-native", "status": "passed", "provider": owner.provider,
        "mode": owner.mode, "scenario": owner.scenario,
        "task_budget": TASK_BUDGET, "canonical_task_budget": CANONICAL_TASK_BUDGET,
        "requested_model": getattr(owner.args, "model", None),
        "requested_effort": getattr(owner.args, "effort", None),
        **owner.provider_runtime_receipt(),
        "tasks": {"fresh": task_id},
        **owner.production_acp_receipt({"fresh": task_id}),
        "provider_sessions": {"fresh": session},
        "unshown_question": observation,
        "provider_launches": 1, "replay_launches": 0,
        "credentials_in_receipt": False,
        **owner.lifecycle_receipt(),
    }
    return 0
