"""Release operations retain state for any command code with unresolved ownership."""

from __future__ import annotations

from scripts.acceptance.processes.control.contracts import CommandFailure


UNRESOLVED_OWNERSHIP_CODES = frozenset({
    CommandFailure.TIMEOUT.value, CommandFailure.TERMINATION_TIMEOUT.value,
    CommandFailure.TERMINATION_FAILED.value, CommandFailure.CAPTURE_UNAVAILABLE.value,
})
