"""Reconcile a withheld admission response and prove exactly one provider start."""

from __future__ import annotations
from scripts.acceptance.remote.errors import AcceptanceError
from scripts.acceptance.remote.session import Exercise
from scripts.acceptance.remote.wire import object_value


def verify_withheld_ack_task(run: Exercise, task: str) -> None:
    run.inside("test", "-f", "/lost-ack-" + task)
    launches = run.inside(
        "python3",
        "-c",
        "from pathlib import Path;import sys;print(len(list((Path('/root/.pi/remote-fixture-invocations')/sys.argv[1]).glob('*.json'))))",
        task,
    ).strip()
    if launches != b"1":
        raise AcceptanceError(
            "withheld acknowledgment actual provider invocation count must be one, observed "
            + launches.decode()
        )


def exercise_acknowledgments(run: Exercise) -> None:
    recovered = run.dispatch(
        "lost-ack", delay=2, budget="30s", ack_failure="disconnect"
    )
    if run.await_terminal(recovered).get("publication") != "committed":
        raise AcceptanceError(
            "accepted task was not recovered after acknowledgment loss"
        )
    verify_withheld_ack_task(run, recovered)
    uncertain = run.dispatch(
        "endpoint-failure", delay=2, budget="30s", ack_failure="endpoint"
    )
    reconciled = run.delegate("remote", "reconcile", "remote:" + uncertain)
    if (
        reconciled.get("task_id") != "remote:" + uncertain
        or object_value(reconciled.get("remote"), "reconciled response").get(
            "existing"
        )
        is not True
    ):
        raise AcceptanceError(
            "explicit reconciliation did not recover the same accepted task"
        )
    if run.await_terminal(uncertain).get("publication") != "committed":
        raise AcceptanceError(
            "accepted task was not recovered after explicit endpoint failure"
        )
    verify_withheld_ack_task(run, uncertain)
