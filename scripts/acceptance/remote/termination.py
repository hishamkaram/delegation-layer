"""Distinguish explicit user cancellation from active budget expiry."""

from __future__ import annotations
from scripts.acceptance.remote.errors import AcceptanceError
from scripts.acceptance.remote.session import Exercise


def verify_cancellation(run: Exercise) -> None:
    canceled = run.dispatch("cancel", delay=30, budget="35s")
    run.await_fixture_invocation(canceled)
    run.delegate("cancel", "remote:" + canceled)
    canceled_observation = run.await_terminal(canceled)
    continuation = canceled_observation.get("continuation")
    failure = canceled_observation.get("failure")
    if (
        canceled_observation.get("status") != "interrupted"
        or canceled_observation.get("outcome") is not None
        or not isinstance(continuation, dict)
        or continuation.get("reason") != "task was cancelled by the user"
        or continuation.get("resumable") is not False
        or not isinstance(failure, dict)
        or failure.get("code") != "task_interrupted"
        or failure.get("next_action") != "stop_and_report"
    ):
        raise AcceptanceError(
            "active cancellation did not retain its public interruption and user-stop evidence"
        )


def exercise_expiry(run: Exercise) -> None:
    # Require running work before testing expiry, so startup failure cannot
    # be mistaken for enforcement of the active provider's original budget.
    expired = run.dispatch("expiry", delay=30, budget="10s")
    run.await_fixture_invocation(expired)
    observation = run.await_terminal(expired)
    if observation.get("status") != "timed_out":
        raise AcceptanceError("original execution budget was not enforced")
