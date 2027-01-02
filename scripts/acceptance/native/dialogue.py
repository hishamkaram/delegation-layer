"""Live controls: a person answers, guides or ignores a task.

Each control runs one interactive task. What the provider received and wrote
comes from its own sealed stream, never from what the model claims.
"""

from __future__ import annotations

from collections.abc import Callable, Mapping
from dataclasses import dataclass, field
import json
import secrets
import time

from scripts.acceptance.evidence.files import read_json, write_json
from scripts.acceptance.evidence.records import parse_json_output
from scripts.acceptance.evidence.validation import AcceptanceFailure, require
from scripts.acceptance.native.constants import CaseTaskBudget, ORDINARY_TASK_BUDGET, TIMEOUT_SOURCE_RUNNER_RESULTS
from scripts.acceptance.native.constants import WATCH_SECONDS
from scripts.acceptance.native.errors import BlockedFailure
from scripts.acceptance.native.guidance.answers import sections
from scripts.acceptance.native.permissions import sealed_stdout
from scripts.acceptance.native.question import interactive_request
from scripts.acceptance.native.workspace import workspace_snapshot
from scripts.acceptance.paths.operations import write_bytes
from scripts.acceptance.tasks.publication import read_outcome_payload, verify_collected_outcome
from scripts.acceptance.supervisor.queue_policy import done_result

UNANSWERED_BUDGET = CaseTaskBudget("1m", "1m0s", 60_000_000_000, 90)
SLEEP_COMMAND = "sleep 12"
ASK = ("First call your native `{tool}` tool exactly once, with the single question `Choose a color`, the header "
       "`Color` and the options `Blue` and `Green`. Wait for the answer. ")
# OpenCode's own words for a question call that its client cannot show. A call
# that a rule denies, or that has invalid input, fails with other words.
UNSHOWN = "The question couldn't be shown to the user in this client."
# The CLI's own words for a message that comes after the interaction closed.
ENDED = "task interaction has ended"
UNTOUCHED = "Do not modify files, use the network or access paths outside the workspace.\n"


@dataclass(frozen=True)
class Asking:
    """The provider's question tool, and the values of its two options."""

    tool: str
    values: tuple[str, str]

    def brief(self, then: str) -> str:
        return ASK.format(tool=self.tool) + then + UNTOUCHED


OPENCODE, ANTIGRAVITY, CLAUDE = "opencode:run", "antigravity:print", "claude:print"
# Antigravity numbers its options, so a reply that sent the label would not choose one.
ASKING = {OPENCODE: Asking("question", ("Blue", "Green")), ANTIGRAVITY: Asking("ask_question", ("1", "2"))}


@dataclass
class Message:
    """One root message of the native stream; lines count from one."""

    first_line: int
    text: str = ""


@dataclass
class Stream:
    """What one OpenCode task wrote, read without Delegate's own rules."""

    messages: list[Message] = field(default_factory=list)
    # The lines on which OpenCode said it took guidance.
    injected: list[int] = field(default_factory=list)
    question_lines: list[int] = field(default_factory=list)
    unshown_question: bool = False
    running_tools: set[str] = field(default_factory=set)
    running_at_injection: bool = False
    # writing means no thought or command followed the last text yet.
    writing: bool = False
    # interrupted means OpenCode was writing its latest message when it took the
    # first guidance, or went on with that message before it started a command.
    interrupted: bool = False
    may_resume: bool = False
    # OpenCode ended the turn.
    ended: bool = False

    def open_message(self) -> Message | None:
        """The message OpenCode had begun when it took the first guidance."""
        begun = [message for message in self.messages if message.first_line < self.injected[0]]
        return begun[-1] if begun else None


def read_stream(stdout: bytes) -> Stream:
    stream = Stream()
    known: dict[str, Message] = {}
    for number, line in enumerate(stdout.split(b"\n"), start=1):
        try:
            record = json.loads(line)
        except (UnicodeError, ValueError, RecursionError):
            # The last line of a running task can still be cut.
            continue
        if not isinstance(record, dict):
            continue
        result = record.get("result")
        if isinstance(result, dict) and "stopReason" in result:
            stream.ended = True
        if isinstance(result, dict) and result.get("outcome") == "injected":
            if not stream.injected:
                stream.running_at_injection = bool(stream.running_tools)
                stream.interrupted = stream.writing
                stream.may_resume = not stream.writing and not stream.running_tools
            stream.injected.append(number)
        if record.get("method") == "elicitation/create":
            stream.question_lines.append(number)
        params = record.get("params")
        update = params.get("update") if isinstance(params, dict) else None
        if isinstance(update, dict) and "opencode/child-session" not in (update.get("_meta") or {}):
            _apply(stream, known, update, number)
    return stream


def _apply(stream: Stream, known: dict[str, Message], update: Mapping[str, object], number: int) -> None:
    kind = update.get("sessionUpdate")
    if kind == "agent_message_chunk":
        identity = str(update.get("messageId"))
        if stream.may_resume and stream.messages and known.get(identity) is stream.messages[-1]:
            stream.interrupted = True
        stream.may_resume = False
        if identity not in known:
            known[identity] = Message(number)
            stream.messages.append(known[identity])
            # OpenCode starts a message only after the commands before it ended.
            stream.running_tools.clear()
        content = update.get("content")
        known[identity].text += str(content.get("text", "")) if isinstance(content, dict) else ""
        stream.writing = True
    elif kind == "agent_thought_chunk":
        stream.writing = False
    elif kind in {"tool_call", "tool_call_update"}:
        call = str(update.get("toolCallId"))
        if kind == "tool_call":
            stream.writing = stream.may_resume = False
            stream.running_tools.add(call)
        output = update.get("rawOutput")
        error = output.get("error") if isinstance(output, dict) else None
        if update.get("status") == "failed" and isinstance(error, str) and error.startswith(UNSHOWN):
            stream.unshown_question = True
        if update.get("status") in {"completed", "failed"}:
            stream.running_tools.discard(call)


def result_parts(payload: bytes) -> list[tuple[str, str]]:
    """Split a result into its answers; a plain result is one caller answer."""
    found = sections(payload)
    require([answer.result_index for answer in found] == list(range(len(found))), "the answers are not numbered in order")
    require({answer.origin for answer in found} <= {"caller", "guidance"}, "an answer has an unexpected origin")
    return [(answer.origin, answer.body.decode()) for answer in found]


def verify_guided_answer(payload: bytes, stream: Stream) -> dict[str, object]:
    """Require every answer to be a whole native message and none that guidance interrupted to be lost."""
    if not stream.injected:
        raise BlockedFailure("OpenCode did not take the guidance into the turn; nothing was proved")
    require(len(stream.injected) == 1, "OpenCode took one guidance message more than once")
    parts = result_parts(payload)
    written = [message.text for message in stream.messages if message.text.strip()]
    texts = [text for _, text in parts]
    require(bool(written) and texts[-1] == written[-1], "the result does not end with OpenCode's final message")
    position = -1
    for text in texts:
        require(text in written[position + 1:], "an answer is not a whole message of OpenCode, in order")
        position = written.index(text, position + 1)
    require([origin for origin, _ in parts] == ["caller"] + ["guidance"] * (len(parts) - 1),
            "the answers name the wrong origin")
    begun = stream.open_message()
    kept = begun is not None and begun.text in texts
    if begun is not None and begun.text.strip() and stream.interrupted:
        require(kept, "the answer that OpenCode was writing when it took the guidance is lost")
    return {"native_messages": len(written), "answers": len(parts), "answer_begun_before_guidance": begun is not None,
            "earlier_answer_kept": kept}


def _stream_so_far(owner, task_id: str) -> Stream:
    path = owner.state / "tasks" / task_id / "raw" / "stdout"
    return read_stream(path.read_bytes()) if path.is_file() else Stream()


def _control(owner, name: str, command: str, task_id: str, *flags: object) -> str:
    message_id = secrets.token_hex(16)
    response = parse_json_output(owner.direct(
        name, [*owner.task_command_prefix(), command, task_id, *flags, "--id", message_id, "--json"],
        expected={0, 2}, timeout=45), name)
    if response.get("error") == ENDED and _stream_so_far(owner, task_id).ended:
        raise BlockedFailure(f"the provider ended the turn before {name} was sent; nothing was proved")
    delivery = response.get("delivery")
    require(response.get("task_id") == task_id and isinstance(delivery, dict) and
            delivery.get("message_id") == message_id, f"{name} returned no delivery for its message")
    write_json(owner.output / f"{name}.json", response)
    return message_id


def steer(owner, task_id: str, text: str) -> str:
    brief = owner.briefs / "guidance.txt"
    write_bytes(brief, text.encode())
    return _control(owner, "steer", "steer", task_id, "--brief", brief)


def wait_for_stream(owner, task_id: str, ready: Callable[[Stream], bool], label: str) -> Stream:
    deadline = time.monotonic() + WATCH_SECONDS
    while time.monotonic() < deadline:
        # The exit is read first, so the stream read after it is complete.
        exited = (owner.state / "tasks" / task_id / "provider.exit").exists()
        stream = _stream_so_far(owner, task_id)
        if ready(stream):
            return stream
        if exited:
            raise BlockedFailure(f"the task ended before {label}; nothing was proved")
        time.sleep(0.02)
    raise BlockedFailure(f"the provider never reached {label}; nothing was proved")


def pending_question(owner, task_id: str) -> tuple[str, str]:
    """Return the request ID and the question ID of the one color question."""
    wait_for_stream(owner, task_id, lambda stream: bool(stream.question_lines) or stream.unshown_question,
                    "its question")
    state, _, _ = owner.wait_for_interaction(task_id, pending=True)
    requests = state["pending_requests"]
    require(len(requests) == 1 and requests[0].get("dismissible") is True, "the question cannot be declined")
    questions = requests[0].get("questions")
    require(isinstance(questions, list) and len(questions) == 1, "the question and its own-answer field are not one")
    question = questions[0]
    offered = question.get("options") or [choice.get("value") for choice in question.get("choices", [])]
    require(offered == list(ASKING[owner.provider].values) and question.get("free_text") is True and
            question.get("optional") is True and "Choose a color" in str(question.get("text")),
            "the question changed on its way")
    return requests[0]["id"], question["id"]


def _guide_tool(owner, task_id: str) -> str:
    wait_for_stream(owner, task_id, lambda stream: bool(stream.running_tools), "a running command")
    return steer(owner, task_id, "Change of plan: reply with exactly `MANGO` and nothing else.\n")


def _guide_answer(owner, task_id: str) -> str:
    wait_for_stream(owner, task_id, lambda stream: bool(stream.messages), "its answer")
    return steer(owner, task_id, "Also answer this now: reply with exactly `MANGO` and nothing else.\n")


def _answer(owner, task_id: str) -> str:
    request, question = pending_question(owner, task_id)
    answers = owner.briefs / "answers.json"
    write_json(answers, {question: [ASKING[owner.provider].values[1]]})
    return _control(owner, "reply", "reply", task_id, "--request", request, "--answers", answers)


def _decline(owner, task_id: str) -> str:
    request, _ = pending_question(owner, task_id)
    return _control(owner, "reply", "reply", task_id, "--request", request, "--decline")


def _leave_open(owner, task_id: str) -> None:
    pending_question(owner, task_id)


def _leave_claude_open(owner, task_id: str) -> None:
    pending, _, _ = owner.wait_for_interaction(task_id, pending=True)
    interactive_request(pending)


def _verify_tool(payload: bytes, stream: Stream) -> dict[str, object]:
    if stream.injected and not stream.running_at_injection:
        raise BlockedFailure("OpenCode took the guidance when no command was running; nothing was proved")
    verified = verify_guided_answer(payload, stream)
    require(payload.decode().strip() == "MANGO", "the guidance did not change the work")
    return verified


def _verify_answers(payload: bytes, stream: Stream) -> dict[str, object]:
    observed = verify_guided_answer(payload, stream)
    if not stream.interrupted:
        raise BlockedFailure("the guidance interrupted no text of OpenCode; nothing was proved")
    if len(result_parts(payload)) < 2:
        raise BlockedFailure("OpenCode wrote one answer only, so a result with several answers was not proved")
    return observed


def _verify_color(payload: bytes, stream: Stream) -> dict[str, object]:
    require(len(stream.question_lines) == 1 and payload.decode().strip() == "COLOR Green",
            "the answer did not reach the provider")
    return {"answers": 1}


def _verify_skipped(payload: bytes, stream: Stream) -> dict[str, object]:
    require(len(stream.question_lines) == 1 and payload.decode().strip() == "COLOR none",
            "the task did not go on without the declined answer")
    return {"answers": 1}


@dataclass(frozen=True)
class Control:
    brief: str
    converse: Callable[[object, str], str | None]
    # verify checks a committed result; the other endings have none.
    verify: Callable[[bytes, Stream], dict[str, object]] | None = None
    diagnostic: str | None = None


def _asking_controls(provider: str) -> dict[str, Control]:
    asking = ASKING[provider]
    return {
        "answered-question": Control(asking.brief(
            "Then reply with exactly `COLOR <answer>`, where `<answer>` is the chosen option. "), _answer, _verify_color),
        "unanswered-question": Control(asking.brief("Then reply with the chosen option. "), _leave_open),
    }


CONTROLS = {
    OPENCODE: {
        "guided-tool": Control(
            f"Run the shell command `{SLEEP_COMMAND}` once, in the foreground. When it has ended, reply with exactly "
            f"`PAPAYA`. {UNTOUCHED}", _guide_tool, _verify_tool),
        "guided-answer": Control(
            f"Use no tools. Write a plain text of about 250 words about rivers. {UNTOUCHED}",
            _guide_answer, _verify_answers),
        # OpenCode ends the turn at a declined question.
        "declined-question": Control(ASKING[OPENCODE].brief("Then reply with the chosen option. "), _decline,
                                     diagnostic="turn_ended_after_question"),
        **_asking_controls(OPENCODE),
    },
    # The guidance scenario guides Antigravity.
    ANTIGRAVITY: {
        # Antigravity tells the model that the user skipped the question, and goes on.
        "declined-question": Control(ASKING[ANTIGRAVITY].brief(
            "Then reply with exactly `COLOR <answer>`, where `<answer>` is the chosen option, or `none` if the "
            "question was skipped. Do not ask again. "), _decline, _verify_skipped),
        **_asking_controls(ANTIGRAVITY),
    },
    # The guidance scenario answers and guides Claude.
    CLAUDE: {
        "unanswered-question": Control(
            "Call your AskUserQuestion tool once, with exactly one single-select question `Choose a color` and exactly "
            f"two options, `Blue` and `Green`. Then reply with the chosen option. {UNTOUCHED}", _leave_claude_open),
    },
}
SCENARIOS = frozenset(scenario for controls in CONTROLS.values() for scenario in controls)
PERMISSIONS = {OPENCODE: ("workspace-write",), ANTIGRAVITY: ("workspace-write",), CLAUDE: ("read-only", "workspace-write")}
TASK = "dialogue"


def supports(scenario: str, provider: str, permission: str) -> bool:
    return permission in PERMISSIONS.get(provider, ()) and scenario in CONTROLS[provider]


def requirement(scenario: str) -> str:
    """Name every provider and permission mode that runs the scenario."""
    cases = " or ".join(f"{provider} with {' or '.join(PERMISSIONS[provider])}"
                        for provider, controls in CONTROLS.items() if scenario in controls)
    return f"{scenario} scenario requires {cases}"


def budget(scenario: str) -> CaseTaskBudget:
    """Return the scenario's budget. Only a question that nobody answers has to run out of time."""
    return UNANSWERED_BUDGET if scenario == "unanswered-question" else ORDINARY_TASK_BUDGET


def budget_tasks(scenario: str | None, tasks: Mapping[str, str]) -> list[str]:
    """Name the task that must end by its own budget, so that its closure is expected."""
    return [tasks[TASK]] if budget(scenario or "") is UNANSWERED_BUDGET and TASK in tasks else []


def _rows(state: Mapping[str, object], name: str) -> list[dict[str, object]]:
    rows = state.get(name) or []
    if not isinstance(rows, list):
        raise AcceptanceFailure(f"{name} is not a list")
    return rows


def _verify_state(state: Mapping[str, object], message_id: str | None) -> dict[str, object]:
    """Require a closed interaction that names each message and question as they ended."""
    require(state.get("closed") is True and not state.get("pending_requests"), "the interaction did not close")
    unanswered, deliveries = _rows(state, "unanswered_requests"), _rows(state, "deliveries")
    if message_id is None:
        require(len(unanswered) == 1 and not deliveries, "the open question is not reported as unanswered")
    else:
        require(not unanswered, "an answered question is still reported as unanswered")
        require([(item.get("message_id"), item.get("state")) for item in deliveries] == [(message_id, "sent")],
                "the message was not reported as sent")
    return {"unanswered_requests": len(unanswered), "deliveries": [item.get("state") for item in deliveries]}


def _verify_ended_turn(owner, task_id: str, control: Control, stream: Stream) -> dict[str, object]:
    """Require a rejected task whose diagnostic locates the declined question."""
    response = owner.ops.collect("dialogue-collect", task_id, expected=4)
    outcome, _ = verify_collected_outcome(response, owner.state / "tasks" / task_id, "rejected")
    require(outcome.get("task_id") == task_id, "the rejected outcome names another task")
    notes = [item for item in response.get("diagnostics") or [] if item.get("code") == control.diagnostic]
    require(len(notes) == 1 and notes[0].get("event") in stream.question_lines,
            "the result does not say that the turn ended after the question")
    return {"diagnostic": control.diagnostic, "event": notes[0]["event"]}


def _finish(owner, task_id: str, control: Control) -> tuple[str, dict[str, object]]:
    directory = owner.state / "tasks" / task_id
    if control.verify is not None:
        owner.wait_done(TASK, task_id)
        owner.collect("dialogue-collect", task_id)
        owner.task_binding(task_id)
        record = owner.records["dialogue-collect"]
        stream = read_stream(sealed_stdout(directory, read_json(directory / "provider.exit")))
        observed = control.verify(read_outcome_payload(directory, record["outcome"]), stream)
        owner.replay({TASK: record}, names=(TASK,))
        return "committed", observed
    row = owner.wait_done(TASK, task_id, expected_result=TIMEOUT_SOURCE_RUNNER_RESULTS)
    owner.ops.expect_terminal_result(TASK, done_result(row))
    chosen = budget(owner.scenario)
    owner._request_binding(task_id, require_started_evidence=True, budget=chosen.canonical, budget_nanos=chosen.nanos)
    if control.diagnostic is None:
        owner.wait_timed_out(task_id)
        return "timed_out", {}
    stream = read_stream(sealed_stdout(directory, read_json(directory / "provider.exit")))
    return "rejected", _verify_ended_turn(owner, task_id, control, stream)


def run(owner) -> int:
    control, chosen = CONTROLS[owner.provider][owner.scenario], budget(owner.scenario)
    before = workspace_snapshot(owner.workspace)
    brief = owner.briefs / "dialogue.txt"
    write_bytes(brief, control.brief.encode())
    task_id = owner.dispatch(TASK, brief, budget=chosen.requested)
    message_id = control.converse(owner, task_id)
    state, _, _ = owner.wait_for_interaction(task_id)
    ending, observed = _finish(owner, task_id, control)
    interaction = _verify_state(state, message_id)
    session = owner.session_ref(task_id)
    require(workspace_snapshot(owner.workspace) == before, f"{owner.scenario} control changed the workspace")
    owner.shutdown()
    owner.success_receipt = {
        "gate": "acceptance-native", "status": "passed", "provider": owner.provider,
        "mode": owner.mode, "scenario": owner.scenario,
        "task_budget": chosen.requested, "canonical_task_budget": chosen.canonical,
        "requested_model": getattr(owner.args, "model", None),
        "requested_effort": getattr(owner.args, "effort", None),
        **owner.provider_runtime_receipt(),
        "tasks": {TASK: task_id}, "provider_sessions": {TASK: session},
        "ending": ending, "interaction": interaction, "observed": observed,
        "provider_launches": 1, "replay_launches": 0,
        "credentials_in_receipt": False,
        **owner.lifecycle_receipt(),
    }
    return 0
