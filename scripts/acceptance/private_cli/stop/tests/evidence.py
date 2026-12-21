"""Canonical stop fixture identities, deadline and terminal observations."""


TASK = "a" * 32
ROOT = "b" * 32
LIVE_LEASE_OBSERVATION_SECONDS = 30
PUEUE_RUNNING_WATCH_SECONDS = 30
CLOSURE_WAIT_SECONDS = 30
BUDGET_DEADLINE = "2026-10-14T00:00:01Z"
# Independent oracle for BUDGET_DEADLINE in Unix nanoseconds (calendar.timegm * 1e9).
BUDGET_DEADLINE_NS = 1791936001000000000


def _budget_closure(*, deadline=BUDGET_DEADLINE, terminated_at="2026-10-14T00:00:02Z", launches=({"pid": 101},)):
    return {
        "intent": {"deadline": deadline, "created_at": "2026-10-14T00:00:00Z"},
        "registration": {"scope_kind": "process-group", "assurance": "cooperative"},
        "worker_wait": {"child_pid": 101, "result": "exit-error", "exit_code": 143,
                        "observed_at": "2026-10-14T00:00:01Z"},
        "launches": list(launches),
        "termination": {"cause": "budget", "scope_empty": True, "observed_at": terminated_at},
    }


def _silence_idle_status(task_id, root_id):
    """Mirror the `status --json` envelope a native output-silence stop reported after its row was reaped.

    The published rejection is answered from stored terminal evidence, so
    liveness stays undetermined and the provider error is retained.
    """
    return {
        "task_id": task_id, "root_id": root_id, "status": "idle_timed_out",
        "admission": "unknown", "liveness": "undetermined", "publication": "rejected",
        "outcome": {"verdict": "rejected"}, "error": "provider_failed: Pi reported a failed or interrupted completion.",
        "last_provider_output_at": "2026-10-14T00:00:00Z",
        "continuation": {"mode": "native", "resumable": True, "predecessor_task_id": task_id},
        "failure": {"code": "task_idle_timed_out", "stage": "status", "next_action": "continue_task"},
    }
