"""The dialogue controls accept only what OpenCode's own stream proves."""

from __future__ import annotations

from collections.abc import Generator, Mapping
from contextlib import contextmanager
import json
from pathlib import Path
import sys
import tempfile
from types import SimpleNamespace
import unittest

repository_root = str(Path(__file__).resolve().parents[4])
if repository_root not in sys.path:
    sys.path.insert(0, repository_root)

from scripts.acceptance.evidence.validation import AcceptanceFailure
from scripts.acceptance.native import dialogue
from scripts.acceptance.native.dispatch import dispatch_argv
from scripts.acceptance.native.errors import BlockedFailure
from scripts.acceptance.native.selection import _scenario


def line(**fields: object) -> bytes:
    return json.dumps({"jsonrpc": "2.0", **fields}).encode()


def update(**fields: object) -> bytes:
    return line(method="session/update", params={"sessionId": "ses_fixture", "update": fields})


def text(message: str, value: str, **extra: object) -> bytes:
    return update(sessionUpdate="agent_message_chunk", messageId=message,
                  content={"type": "text", "text": value}, **extra)


def thought(message: str) -> bytes:
    return update(sessionUpdate="agent_thought_chunk", messageId=message, content={"type": "text", "text": "hm"})


UNSHOWN = update(sessionUpdate="tool_call_update", toolCallId="call_q", title="question", status="failed", rawOutput={
    "error": "The question couldn't be shown to the user in this client. Continue without an answer."})
DENIED = update(sessionUpdate="tool_call_update", toolCallId="call_q", title="question", status="failed",
                rawOutput={"error": "The user rejected permission to use this tool.",
                           "output": "The question couldn't be shown to the user in this client."})
QUESTION = line(id=0, method="elicitation/create", params={"mode": "form"})
TURN_ENDED = line(id=3, result={"stopReason": "end_turn"})
INJECTED = line(id="delegate-steer-1", result={"outcome": "injected"})
TOOL = update(sessionUpdate="tool_call", toolCallId="call_1", status="pending")
TOOL_RUNS = update(sessionUpdate="tool_call_update", toolCallId="call_1", status="in_progress")
TOOL_DONE = update(sessionUpdate="tool_call_update", toolCallId="call_1", status="completed")


def stream(*lines: bytes) -> dialogue.Stream:
    return dialogue.read_stream(b"\n".join(lines) + b"\n")


def several(*parts: tuple[str, str]) -> bytes:
    return b"[delegate responses v1]\n" + b"".join(
        f"[delegate response result_index={index} origin={origin} bytes={len(value.encode())}]\n{value}\n".encode()
        for index, (origin, value) in enumerate(parts))


def verify(control: str, payload: bytes, seen: dialogue.Stream, provider: str = dialogue.OPENCODE) -> dict[str, object]:
    check = dialogue.CONTROLS[provider][control].verify
    if check is None:
        raise AssertionError(f"{control} has no check of a committed result")
    return check(payload, seen)


class StreamTests(unittest.TestCase):
    def test_guidance_during_a_command_is_told_from_guidance_after_it(self):
        self.assertTrue(stream(TOOL, INJECTED, TOOL_DONE).running_at_injection)
        self.assertFalse(stream(TOOL, TOOL_DONE, INJECTED).running_at_injection)

    def test_a_subagent_writes_no_root_message(self):
        child = text("child", "aside", _meta={"opencode/child-session": {"sessionID": "ses_child"}})
        self.assertEqual([message.text for message in stream(child, text("m1", "a"), text("m1", "b")).messages], ["ab"])

    def test_a_cut_last_line_of_a_running_task_is_skipped(self):
        self.assertEqual(len(dialogue.read_stream(text("m1", "a") + b'\n{"jsonrpc":').messages), 1)


class GuidedAnswerTests(unittest.TestCase):
    during_text = stream(text("m1", "Rivers é"), INJECTED, text("m1", " run."), text("m2", "MANGO"))

    resumption = (text("m1", "Rivers é"), thought("m1"), INJECTED, text("m1", " run."), text("m2", "MANGO"))
    resumed = stream(*resumption)

    def test_both_answers_pass(self):
        for name, seen in (("during the text", self.during_text), ("between two parts of it", self.resumed)):
            with self.subTest(name):
                observed = verify(
                    "guided-answer", several(("caller", "Rivers é run."), ("guidance", "MANGO")), seen)
                self.assertEqual((observed["answers"], observed["earlier_answer_kept"]), (2, True))

    def test_text_that_goes_on_only_after_a_command_was_not_interrupted(self):
        for name, steps in (("started later", (thought("m1"), INJECTED, TOOL, TOOL_DONE)),
                            ("still running", (TOOL, INJECTED, TOOL_DONE))):
            seen = stream(text("m1", "Rivers"), *steps, text("m1", " run."), text("m2", "MANGO"))
            with self.subTest(name), self.assertRaises(BlockedFailure):
                verify("guided-answer", b"MANGO", seen)

    def test_a_lost_cut_reordered_or_mislabelled_answer_fails(self):
        cases = {"lost": b"MANGO", "cut": several(("caller", "Rivers"), ("guidance", "MANGO")),
                 "reordered": several(("caller", "MANGO"), ("guidance", "Rivers é run.")),
                 "mislabelled": several(("guidance", "Rivers é run."), ("guidance", "MANGO")),
                 "wrong length": several(("caller", "Rivers é run.")).replace(b"bytes=14", b"bytes=13"),
                 "invented": several(("caller", "Rivers é run."), ("guidance", "PAPAYA"))}
        for name, payload in cases.items():
            with self.subTest(name), self.assertRaises(AcceptanceFailure):
                dialogue.verify_guided_answer(payload, self.during_text)

    def test_a_run_that_could_not_show_the_behavior_is_blocked(self):
        tool, answer = "guided-tool", "guided-answer"
        for name, control, seen in (
                ("never took it", answer, stream(text("m1", "MANGO"))),
                ("never took it, tool", tool, stream(TOOL, TOOL_DONE, text("m1", "MANGO"))),
                ("after the command", tool, stream(TOOL, TOOL_DONE, INJECTED, text("m1", "MANGO"))),
                ("one message only", answer, stream(text("m1", "MAN"), INJECTED, text("m1", "GO"))),
                ("during the last message", answer, stream(text("m1", "Rivers"), TOOL, TOOL_DONE, text("m2", "MAN"),
                                                           INJECTED, text("m2", "GO"))),
                ("during a command", answer, stream(text("m1", "Rivers"), TOOL, INJECTED, TOOL_DONE, text("m2", "MANGO")))):
            with self.subTest(name), self.assertRaises(BlockedFailure):
                verify(control, b"MANGO", seen)

    def test_an_answer_that_ended_before_the_guidance_is_not_lost(self):
        seen = stream(text("m1", "Rivers"), thought("m2"), INJECTED, text("m2", "La"), text("m2", "kes"),
                      text("m3", "MANGO"))
        payload = several(("caller", "Lakes"), ("guidance", "MANGO"))
        self.assertFalse(dialogue.verify_guided_answer(payload, seen)["earlier_answer_kept"])
        with self.assertRaises(BlockedFailure):
            verify("guided-answer", payload, seen)

    def test_a_broken_result_is_a_failure_and_never_blocked(self):
        tool, answer = "guided-tool", "guided-answer"
        for name, control, payload, seen in (
                ("taken twice", answer, b"MANGO", stream(INJECTED, INJECTED, text("m1", "MANGO"))),
                ("lost", answer, b"MANGO", self.during_text),
                ("lost after a thought", answer, b"MANGO", self.resumed),
                ("lost after a command that never reported its end", answer, b"MANGO", stream(TOOL, *self.resumption)),
                ("lost after a late report of a command", answer, b"MANGO",
                 stream(TOOL, self.resumption[0], TOOL_RUNS, *self.resumption[1:])),
                ("one message, cut", answer, b"MAN", stream(text("m1", "MAN"), INJECTED, text("m1", "GO"))),
                ("ignored", tool, b"PAPAYA", stream(TOOL, INJECTED, TOOL_DONE, text("m1", "PAPAYA")))):
            with self.subTest(name), self.assertRaises(AcceptanceFailure) as raised:
                verify(control, payload, seen)
            self.assertNotIsInstance(raised.exception, BlockedFailure, name)

    def test_guidance_during_the_command_needs_one_answer_only(self):
        self.assertEqual(verify("guided-tool", b"MANGO", stream(TOOL, INJECTED, TOOL_DONE, text("m1", "MANGO")))["answers"], 1)


class ControlTests(unittest.TestCase):
    @contextmanager
    def owner(self, *written: bytes, exited: bool = False, **fields: object) -> Generator[SimpleNamespace, None, None]:
        """A task whose provider has written these lines so far."""
        with tempfile.TemporaryDirectory() as root:
            task = Path(root) / "tasks" / "task"
            (task / "raw").mkdir(parents=True)
            (task / "raw" / "stdout").write_bytes(b"".join(item + b"\n" for item in written))
            if exited:
                (task / "provider.exit").touch()
            yield SimpleNamespace(state=Path(root), output=Path(root), task_command_prefix=lambda: ["delegate"], **fields)

    def send(self, code: int, response: Mapping[str, object], *written: bytes) -> str:
        with self.owner(*written) as owner:
            def direct(_name: str, argv: list[object], *, expected: set[int], timeout: float) -> SimpleNamespace:
                self.assertIn(code, expected)
                self.assertGreater(timeout, 0)
                message = argv[argv.index("--id") + 1]
                (owner.output / "stdout").write_text(json.dumps(response).replace("MESSAGE", str(message)))
                return SimpleNamespace(directory=owner.output)

            owner.direct = direct
            return dialogue._control(owner, "steer", "steer", "task")

    def test_only_a_turn_that_ended_first_blocks_a_refused_message(self):
        receipt = {"task_id": "task", "delivery": {"message_id": "MESSAGE"}}
        self.assertEqual(len(self.send(0, receipt, text("m1", "a"))), 32)
        closed = {"schema_version": 1, "command": "steer", "task_id": "task", "error": "task interaction has ended"}
        with self.assertRaises(BlockedFailure):
            self.send(2, closed, text("m1", "a"), TURN_ENDED)
        for name, response, written in (("closed while the turn runs", closed, [text("m1", "a")]),
                                        ("another refusal", {**closed, "error": "steering is unavailable"}, [TURN_ENDED])):
            with self.subTest(name), self.assertRaises(AcceptanceFailure) as raised:
                self.send(2, response, *written)
            self.assertNotIsInstance(raised.exception, BlockedFailure)

    def test_only_a_model_that_never_asked_blocks_a_missing_question(self):
        def missing(_task: str, *, pending: bool) -> None:
            self.assertTrue(pending)
            raise AcceptanceFailure("native interaction closed without the required pending question")

        for name, written in (("never asked", text("m1", "Green")), ("denied by a rule", DENIED)):
            with self.subTest(name), self.owner(written, TURN_ENDED, exited=True) as owner:
                with self.assertRaises(BlockedFailure):
                    dialogue.pending_question(owner, "task")
        for name, written in (("asked", QUESTION), ("could not be shown", UNSHOWN)):
            with self.subTest(name), self.owner(written, TURN_ENDED, exited=True, wait_for_interaction=missing) as owner:
                with self.assertRaises(AcceptanceFailure) as raised:
                    dialogue.pending_question(owner, "task")
                self.assertNotIsInstance(raised.exception, BlockedFailure)


class QuestionTests(unittest.TestCase):
    def test_a_declined_question_goes_on_only_with_antigravity(self):
        asked = stream(QUESTION, text("m1", "COLOR none"))
        verify("declined-question", b"COLOR none", asked, dialogue.ANTIGRAVITY)
        for name, payload, seen in (("guessed", b"COLOR Blue", asked), ("never asked", b"COLOR none", stream()),
                                    ("asked again", b"COLOR none", stream(QUESTION, QUESTION))):
            with self.subTest(name), self.assertRaises(AcceptanceFailure):
                verify("declined-question", payload, seen, dialogue.ANTIGRAVITY)
        self.assertIsNone(dialogue.CONTROLS[dialogue.OPENCODE]["declined-question"].verify)

    def test_the_offered_values_are_those_of_the_provider(self):
        question = {"id": "q1", "text": "Choose a color", "free_text": True, "optional": True,
                    "choices": [{"value": "1", "label": "Blue"}, {"value": "2", "label": "Green"}]}
        state = {"pending_requests": [{"id": "r", "dismissible": True, "questions": [question]}]}
        with ControlTests().owner(QUESTION, wait_for_interaction=lambda *_, **__: (state, 0, []),
                                  provider=dialogue.ANTIGRAVITY) as owner:
            self.assertEqual(dialogue.pending_question(owner, "task"), ("r", "q1"))
            owner.provider = dialogue.OPENCODE
            with self.assertRaisesRegex(AcceptanceFailure, "changed on its way"):
                dialogue.pending_question(owner, "task")


class InteractionStateTests(unittest.TestCase):
    def test_a_message_ends_as_sent_and_leaves_no_open_question(self):
        state = {"closed": True, "deliveries": [{"message_id": "m", "state": "sent"}]}
        self.assertEqual(dialogue._verify_state(state, "m")["deliveries"], ["sent"])
        for name, change in (("open", {"closed": False}), ("still waiting", {"pending_requests": [{}]}),
                             ("unanswered", {"unanswered_requests": [{}]}),
                             ("unknown", {"deliveries": [{"message_id": "m", "state": "unknown"}]}),
                             ("not a list", {"deliveries": "sent"}),
                             ("another message", {"deliveries": [{"message_id": "n", "state": "sent"}]})):
            with self.subTest(name), self.assertRaises(AcceptanceFailure):
                dialogue._verify_state({**state, **change}, "m")

    def test_a_question_nobody_answers_must_be_listed(self):
        self.assertEqual(dialogue._verify_state({"closed": True, "unanswered_requests": [{}]}, None)
                         ["unanswered_requests"], 1)
        with self.assertRaisesRegex(AcceptanceFailure, "unanswered"):
            dialogue._verify_state({"closed": True}, None)


class SelectionTests(unittest.TestCase):
    def test_each_control_names_the_providers_that_run_it(self):
        for scenario in dialogue.SCENARIOS:
            for provider in (dialogue.OPENCODE, dialogue.ANTIGRAVITY, dialogue.CLAUDE, "codex:exec"):
                for mode in ("workspace-write", "read-only"):
                    with self.subTest(scenario=scenario, provider=provider, mode=mode):
                        if ((mode == "workspace-write" or provider == dialogue.CLAUDE) and
                                scenario in dialogue.CONTROLS.get(provider, {})):
                            self.assertEqual(_scenario(provider, mode, scenario), scenario)
                            continue
                        with self.assertRaisesRegex(AcceptanceFailure, "requires opencode:run"):
                            _scenario(provider, mode, scenario)
        self.assertEqual(set(dialogue.CONTROLS[dialogue.OPENCODE]) - set(dialogue.CONTROLS[dialogue.ANTIGRAVITY]),
                         {"guided-tool", "guided-answer"})
        self.assertEqual(set(dialogue.CONTROLS[dialogue.CLAUDE]), {"unanswered-question"})

    def test_every_control_dispatches_an_interactive_task(self):
        for scenario in dialogue.SCENARIOS:
            owner = SimpleNamespace(provider="opencode:run", mode="workspace-write", workspace="/workspace",
                                    scenario=scenario, args=SimpleNamespace(model=None, effort=None),
                                    task_command_prefix=lambda: ["delegate"])
            self.assertIn("--interactive", dispatch_argv(owner, "a" * 32, Path("/brief")))

    def test_only_the_unanswered_question_ends_by_its_budget(self):
        tasks = {dialogue.TASK: "a" * 32}
        self.assertEqual({scenario for scenario in dialogue.SCENARIOS if dialogue.budget_tasks(scenario, tasks)},
                         {"unanswered-question"})
        self.assertEqual(dialogue.budget_tasks("write", tasks), [])


if __name__ == "__main__":
    unittest.main()
