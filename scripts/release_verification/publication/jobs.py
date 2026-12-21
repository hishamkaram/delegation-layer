"""Require a complete successful CI job inventory for the distribution."""

from __future__ import annotations

from scripts.acceptance.evidence.source import VerificationError
from scripts.release_verification.transport.values import positive_id


STAGE = "publication-preflight"


PRODUCER_JOB = "Distribution build"


INSTALL_JOBS = tuple(f"Distribution install ({host}, {channel})"
                     for host in ("ubuntu-24.04", "macos-latest")
                     for channel in ("shell", "npm", "homebrew"))


CHECK_JOBS = ("Gate (Linux ubuntu-24.04)", "Gate (macOS macos-15)",
              "Agent skill package (ubuntu-24.04)", "Agent skill package (macos-15)")


REQUIRED_JOBS = (PRODUCER_JOB, *INSTALL_JOBS, *CHECK_JOBS)


def _refuse(code: str) -> VerificationError:
    return VerificationError(code, STAGE)


def _require_successful_jobs(rows: list[dict[str, object]], *, run_id: int,
                             head_sha: str, latest_attempt: int) -> None:
    """Validate latest logical jobs; duplicate executions in one attempt are unproven."""
    selected: dict[str, dict[str, object]] = {}
    ambiguous: set[str] = set()
    for row in rows:
        name = row.get("name")
        if not isinstance(name, str) or name not in REQUIRED_JOBS:
            continue
        attempt = positive_id(row.get("run_attempt"), STAGE)
        if row.get("run_id") != run_id or row.get("head_sha") != head_sha or attempt > latest_attempt:
            raise _refuse("distribution_job_source_mismatch")
        previous = selected.get(name)
        previous_attempt = positive_id(previous.get("run_attempt"), STAGE) if previous is not None else None
        if previous_attempt == attempt:
            ambiguous.add(name)
        if previous_attempt is None or attempt > previous_attempt:
            selected[name] = row
            ambiguous.discard(name)
    if set(selected) != set(REQUIRED_JOBS):
        raise _refuse("distribution_job_missing")
    if ambiguous:
        raise _refuse("distribution_job_ambiguous")
    if any((row.get("status"), row.get("conclusion")) != ("completed", "success")
           for row in selected.values()):
        raise _refuse("distribution_job_not_successful")
