"""Identify the producing execution when GitHub carries a job across attempts."""

from __future__ import annotations

from datetime import datetime

from scripts.release_verification.transport.values import positive_id
from scripts.release_verification.publication.jobs import STAGE, _refuse


def _time(value: object) -> datetime:
    if not isinstance(value, str):
        raise _refuse("distribution_job_provenance_unproven")
    try:
        parsed = datetime.fromisoformat(value)
    except ValueError:
        raise _refuse("distribution_job_provenance_unproven") from None
    if parsed.utcoffset() is None:
        raise _refuse("distribution_job_provenance_unproven")
    return parsed


def _execution_identity(row: dict[str, object]) -> dict[str, object]:
    listed = row.get("steps")
    if not isinstance(listed, list) or not listed:
        raise _refuse("distribution_job_provenance_unproven")
    steps: list[dict[str, object]] = []
    for step in listed:
        if not isinstance(step, dict):
            raise _refuse("distribution_job_provenance_unproven")
        number, name, status, conclusion = (step.get(key) for key in ("number", "name", "status", "conclusion"))
        if (type(number) is not int or number <= 0 or not isinstance(name, str) or not name
                or not isinstance(status, str) or not status
                or conclusion is not None and not isinstance(conclusion, str)):
            raise _refuse("distribution_job_provenance_unproven")
        steps.append({"number": number, "name": name, "status": status, "conclusion": conclusion,
                      **{key: _time(step[key]) if step.get(key) is not None else None
                         for key in ("started_at", "completed_at")}})
    return {"status": row.get("status"), "conclusion": row.get("conclusion"), "steps": steps,
            **{key: _time(row.get(key)) for key in ("started_at", "completed_at")}}


def _execution_attempt(rows: list[dict[str, object]], name: str) -> int:
    """Walk copies back to their first original; an intervening rebuild must match."""
    ordered = sorted((row for row in rows if row.get("name") == name),
                     key=lambda row: positive_id(row.get("run_attempt"), STAGE), reverse=True)
    latest_identity: dict[str, object] | None = None
    for index, row in enumerate(ordered):
        attempt = positive_id(row.get("run_attempt"), STAGE)
        if index + 1 < len(ordered) and attempt == ordered[index + 1].get("run_attempt"):
            raise _refuse("distribution_job_ambiguous")
        created, started, completed = (_time(row.get(key)) for key in ("created_at", "started_at", "completed_at"))
        if started > completed:
            raise _refuse("distribution_job_provenance_unproven")
        if latest_identity is not None and _execution_identity(row) != latest_identity:
            raise _refuse("distribution_job_provenance_unproven")
        if created <= started:
            return attempt
        if created <= completed:
            raise _refuse("distribution_job_provenance_unproven")
        if latest_identity is None:
            latest_identity = _execution_identity(row)
    raise _refuse("distribution_job_provenance_unproven")
