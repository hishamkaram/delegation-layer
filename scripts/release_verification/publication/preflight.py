"""Bind the observed CI artifact to its current run and main-branch ancestry."""

from __future__ import annotations

from scripts.release_verification.transport.actions import MAX_PAGES
from scripts.release_verification.transport.actions import PAGE_SIZE
from scripts.release_verification.candidate.observations import CandidateArtifact
from scripts.release_verification.candidate.locator import CANDIDATE_WORKFLOW_PATH
from scripts.release_verification.transport.github import GitHubClient
from scripts.release_verification.transport.values import object_value
from scripts.release_verification.transport.values import positive_id
from scripts.release_verification.publication.jobs import STAGE, PRODUCER_JOB, INSTALL_JOBS, _refuse, _require_successful_jobs
from scripts.release_verification.publication.execution import _execution_attempt


MAX_REPLY_BYTES = 4 * 1024 * 1024


def _run(client: GitHubClient, artifact: CandidateArtifact) -> int:
    locator = artifact.locator
    record = object_value(client.json(
        f"repos/{locator.repository}/actions/runs/{locator.run_id}", limit=MAX_REPLY_BYTES), STAGE)
    owner = object_value(record.get("repository"), STAGE)
    head_owner = object_value(record.get("head_repository"), STAGE)
    if (record.get("id") != locator.run_id or record.get("workflow_id") != artifact.workflow.id
            or record.get("path") not in (CANDIDATE_WORKFLOW_PATH, CANDIDATE_WORKFLOW_PATH + "@main",
                                           CANDIDATE_WORKFLOW_PATH + "@refs/heads/main")
            or owner.get("id") != artifact.repository_id or owner.get("full_name") != locator.repository
            or head_owner.get("id") != artifact.repository_id
            or head_owner.get("full_name") != locator.repository
            or record.get("head_branch") != "main" or record.get("head_sha") != artifact.manifest.source.commit
            or record.get("event") not in ("push", "workflow_dispatch")):
        raise _refuse("distribution_source_untrusted")
    attempt = positive_id(record.get("run_attempt"), STAGE)
    if (record.get("status"), record.get("conclusion")) != ("completed", "success"):
        raise _refuse("distribution_ci_not_successful")
    return attempt


def _jobs(client: GitHubClient, repository: str, run_id: int) -> list[dict[str, object]]:
    rows: list[dict[str, object]] = []
    seen: set[int] = set()
    total: int | None = None
    for page in range(1, MAX_PAGES + 1):
        endpoint = (f"repos/{repository}/actions/runs/{run_id}/jobs"
                    f"?filter=all&per_page={PAGE_SIZE}&page={page}")
        reply = object_value(client.json(endpoint, limit=MAX_REPLY_BYTES), STAGE)
        count, listed = reply.get("total_count"), reply.get("jobs")
        if (type(count) is not int or not 0 <= count <= PAGE_SIZE * MAX_PAGES
                or not isinstance(listed, list) or len(listed) > PAGE_SIZE
                or total is not None and count != total):
            raise _refuse("distribution_jobs_invalid")
        total = count
        for value in listed:
            row = object_value(value, STAGE)
            identity = positive_id(row.get("id"), STAGE)
            if identity in seen:
                raise _refuse("distribution_jobs_invalid")
            seen.add(identity)
            rows.append(row)
        if len(rows) == total:
            return rows
        if len(listed) < PAGE_SIZE or len(rows) > total:
            raise _refuse("distribution_jobs_incomplete")
    raise _refuse("distribution_jobs_incomplete")


def require_publishable(client: GitHubClient, artifact: CandidateArtifact) -> None:
    """Check the actual source/run, all required jobs and the artifact's producer chain."""
    locator = artifact.locator
    identity = object_value(client.json(f"repos/{locator.repository}", limit=MAX_REPLY_BYTES), STAGE)
    if (identity.get("id") != artifact.repository_id or identity.get("full_name") != locator.repository
            or identity.get("private") is not False):
        raise _refuse("publication_repository_not_public")
    run = _run(client, artifact)
    rows = _jobs(client, locator.repository, locator.run_id)
    _require_successful_jobs(rows, run_id=locator.run_id,
                             head_sha=artifact.manifest.source.commit, latest_attempt=run)
    producer = _execution_attempt(rows, PRODUCER_JOB)
    if producer != locator.run_attempt:
        raise _refuse("distribution_artifact_superseded")
    if any(_execution_attempt(rows, name) < producer for name in INSTALL_JOBS):
        raise _refuse("distribution_install_predates_producer")
    commit = object_value(client.json(
        f"repos/{locator.repository}/git/commits/{artifact.manifest.source.commit}", limit=MAX_REPLY_BYTES), STAGE)
    tree = object_value(commit.get("tree"), STAGE)
    if commit.get("sha") != artifact.manifest.source.commit or tree.get("sha") != artifact.manifest.source.tree:
        raise _refuse("distribution_source_mismatch")
    main = object_value(client.json(f"repos/{locator.repository}/branches/main", limit=MAX_REPLY_BYTES), STAGE)
    head = object_value(main.get("commit"), STAGE).get("sha")
    if head != artifact.manifest.source.commit:
        comparison = object_value(client.json(
            # An ancestor compares behind main with no source-only commits;
            # this direction avoids fetching the intervening changes' patches.
            f"repos/{locator.repository}/compare/{head}...{artifact.manifest.source.commit}", limit=MAX_REPLY_BYTES), STAGE)
        ancestor = object_value(comparison.get("merge_base_commit"), STAGE)
        ahead, total = comparison.get("ahead_by"), comparison.get("total_commits")
        if (comparison.get("status") != "behind" or type(ahead) is not int or ahead != 0
                or type(total) is not int or total != 0 or ancestor.get("sha") != artifact.manifest.source.commit):
            raise _refuse("distribution_source_not_on_main")
    if _run(client, artifact) != run:
        raise _refuse("distribution_ci_changed")
