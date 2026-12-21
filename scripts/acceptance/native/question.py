"""Validate the one pending native question before replying or interrupting."""

from scripts.acceptance.evidence.validation import AcceptanceFailure
from scripts.acceptance.evidence.validation import _task_identity
from scripts.acceptance.evidence.validation import require


def interactive_request(state: dict[str, object]) -> tuple[str, str]:
    requests = state.get("pending_requests")
    if not isinstance(requests, list) or len(requests) != 1:
        raise AcceptanceFailure("interactive acceptance did not expose one pending question")
    request = requests[0]
    if not isinstance(request, dict):
        raise AcceptanceFailure("interactive pending question is malformed")
    request_id = request.get("id")
    turn_id = request.get("turn_id")
    # A pending native question need not block: Codex Default mode emits
    # false, while Claude's question request remains true.
    if not (_task_identity(request_id) and isinstance(turn_id, str) and bool(turn_id) and
            type(request.get("blocking")) is bool):
        raise AcceptanceFailure("interactive pending question identity is invalid")
    questions = request.get("questions")
    require(isinstance(questions, list) and len(questions) == 1,
            "interactive acceptance did not expose one question")
    question = questions[0]
    require(isinstance(question, dict) and question.get("id") == "1" and
            question.get("text") == "Choose a color" and
            question.get("options") == ["Blue", "Green"] and
            question.get("multiple") is False,
            "interactive question contract changed")
    return request_id, turn_id
