"""Construct hosted CI attempts, carried jobs and their listing endpoints."""

from copy import deepcopy
from datetime import UTC, datetime, timedelta

from scripts.release_verification.publication import jobs as required_jobs
from scripts.release_tests.candidate.identity import COMMIT, REPOSITORY, RUN_ID


def trusted_metadata(replies):
    replies["repository"]["private"] = False
    replies["attempt"].update(head_branch="main", run_attempt=3, event="push")
    for name in ("repository", "head_repository"):
        replies["attempt"][name]["full_name"] = REPOSITORY


def job(name, attempt=2, identity=1, **changes):
    started = datetime(2026, 1, 1, tzinfo=UTC) + timedelta(hours=attempt)
    finished = started + timedelta(minutes=1)
    return {"id": identity, "name": name, "run_attempt": attempt, "run_id": RUN_ID,
            "head_sha": COMMIT, "status": "completed", "conclusion": "success",
            "created_at": (started - timedelta(seconds=2)).isoformat(),
            "started_at": started.isoformat(), "completed_at": finished.isoformat(),
            "runner_id": 7, "runner_name": "fixture-runner",
            "steps": [{"name": "Prove the candidate", "number": 1, "status": "completed",
                       "conclusion": "success", "started_at": started.isoformat(),
                       "completed_at": finished.isoformat()}], **changes}


def carried(row, attempt=3, identity=100):
    """Observed GitHub rerun shape: new record, unchanged completed execution."""
    return {**deepcopy(row), "id": identity, "run_attempt": attempt,
            "created_at": datetime(2026, 1, 1, attempt, tzinfo=UTC).isoformat(),
            "runner_group_id": None}


def jobs():
    return [job(name, identity=index + 1) for index, name in enumerate(required_jobs.REQUIRED_JOBS)]


def jobs_endpoint(page=1):
    return f"repos/{REPOSITORY}/actions/runs/{RUN_ID}/jobs?filter=all&per_page=100&page={page}"
