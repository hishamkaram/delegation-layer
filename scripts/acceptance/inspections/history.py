"""Resolve the exact ordinary task or the best available aborted attempt."""

from __future__ import annotations

from scripts.acceptance.evidence.validation import require
from scripts.acceptance.inspections.data import InspectionEvidence
from scripts.acceptance.workspaces.admission.evidence import _validate_historical_workspace_attempt
from pathlib import Path


def select_history(state: Path, task: str, candidates: list[InspectionEvidence]) -> InspectionEvidence:
    """Attach validated predecessor attempts to the selected current record."""
    exact = [candidate for candidate in candidates
             if candidate["ordinary_task_matches"] is True]
    current = [candidate for candidate in candidates
               if candidate["historical_aborted"] is False]
    require(len(exact) <= 1,
            f"multiple inspection journals bind ordinary task {task}")
    require(len(current) <= 1,
            f"multiple current inspection journals exist for {task}")
    if exact:
        selected = exact[0]
    elif current:
        selected = current[0]
    else:
        require(candidates, f"inspection journal candidates are absent for {task}")
        require(all(candidate["historical_aborted"] is True
                    for candidate in candidates),
                f"inspection journal history is not positively aborted for {task}")
        selected = max(
            candidates,
            key=lambda candidate: (
                candidate["attempt"]["sequence"]
                if candidate["attempt"] is not None else 0,
                candidate["operation_id"],
            ),
        )
    selected["historical_attempts"] = [
        candidate for candidate in candidates if candidate is not selected
    ]
    for historical in selected["historical_attempts"]:
        _validate_historical_workspace_attempt(
            state, historical["attempt"], selected["request"]["task"],
            selected["root_id"], f"inspection task history for {task}")
    return selected
