"""Bind the private blocking command to the fresh inspection deadline."""

from __future__ import annotations

import shlex
from scripts.acceptance.evidence.validation import AcceptanceFailure
from scripts.acceptance.supervisor.queue_policy import done_result
from scripts.acceptance.evidence.validation import require
from scripts.acceptance.supervisor.queue_policy import row_state


FRESH_INSPECTION_TIMEOUT_SECONDS = 60
EXPIRY_MARGIN_SECONDS = 5
ACCEPTANCE_WATCH_SECONDS = FRESH_INSPECTION_TIMEOUT_SECONDS + 60
RUNNING_EXPIRY_DELAY_MS = (FRESH_INSPECTION_TIMEOUT_SECONDS + EXPIRY_MARGIN_SECONDS) * 1000
BLOCKER_ARGV = ["/bin/sleep", str(FRESH_INSPECTION_TIMEOUT_SECONDS + EXPIRY_MARGIN_SECONDS)]


def validate_blocker_row(row: dict[str, object], numeric: int, group: str, label: str,
                        expected_state: str) -> None:
    """Bind the bounded blocker to its exact identity, argv, and state."""
    row_id = row.get("id")
    if not (isinstance(row_id, int) and not isinstance(row_id, bool) and row_id == numeric):
        raise AcceptanceFailure("bounded blocker numeric identity mismatch")
    require(row.get("group") == group and row.get("label") == label,
            "bounded blocker group or label mismatch")
    require(row_state(row) == expected_state, "bounded blocker state mismatch")
    if expected_state == "Running":
        require(done_result(row) is None, "running blocker already has a terminal result")
    for field in ("command", "original_command"):
        value = row.get(field)
        if not (isinstance(value, str)):
            raise AcceptanceFailure("bounded blocker row is missing " + field)
        try:
            command = shlex.split(value)
        except ValueError as error:
            raise AcceptanceFailure("bounded blocker command is malformed") from error
        require(command == BLOCKER_ARGV, "bounded blocker argv changed")
