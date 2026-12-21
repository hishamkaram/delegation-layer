"""Validate public inspection responses for concurrent admission and expiry."""

from __future__ import annotations

from scripts.acceptance.evidence.validation import AcceptanceFailure
from scripts.acceptance.evidence.validation import require


def validate_concurrent_response(response: dict[str, object], exit_code: int, task_id: str) -> str:
    require(response.get("task_id") == task_id, "concurrent caller changed task identity")
    root = response.get("root_id")
    if not (isinstance(root, str) and len(root) == 32 and
            all(character in "0123456789abcdef" for character in root)):
        raise AcceptanceFailure("concurrent caller omitted a canonical root identity")
    if exit_code == 0:
        require(response.get("admission") == "admitted", "successful caller did not prove admission")
        return root
    failure = response.get("failure")
    if not (exit_code == 1 and response.get("admission") == "unknown" and
            response.get("liveness") == "undetermined" and
            response.get("publication") == "unknown" and isinstance(failure, dict)):
        raise AcceptanceFailure("concurrent caller did not report a bounded non-admitted result")
    stage = failure.get("stage")
    code = failure.get("code")
    next_action = failure.get("next_action")
    task_record = response.get("task_record")
    creation_race = (task_record == "unknown" and code == "dispatch_failed" and
                     stage == "create-task-record" and next_action == "stop_and_report" and
                     response.get("error") == "Delegate could not complete the operation.")
    submission_race = (task_record == "created" and
                       code == "task_submission_preparation_failed" and
                       stage == "prepare-task-submission" and next_action == "check_status" and
                       response.get("error") ==
                       "Delegate created the task record but could not prepare it for submission. "
                       "Check its status before taking further action.")
    require(creation_race or submission_race,
            "concurrent caller failed outside the known task admission race envelope")
    return root


def validate_expired_inspection_response(
        response: dict[str, object], exit_code: int, root_id: str, task_id: str) -> None:
    require(exit_code == 1 and response.get("task_id") == task_id and
            response.get("root_id") == root_id and response.get("task_record") == "unknown" and
            response.get("admission") == "unknown" and
            response.get("liveness") == "undetermined" and
            response.get("publication") == "unknown" and
            response.get("failure") == {
                "code": "provider_preflight_failed",
                "stage": "inspect-provider",
                "next_action": "stop_and_report",
                "inspection": {
                    "class": "admission_deadline_expired",
                    "deadline_state": "expired",
                    "journal_task_id": task_id,
                },
            } and response.get("error") == "Delegate could not complete provider preflight.",
            "expired inspection did not return the stable provider-preflight failure envelope")
