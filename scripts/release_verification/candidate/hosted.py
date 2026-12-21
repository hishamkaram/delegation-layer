"""Read GitHub evidence for a candidate and its producing run."""

from __future__ import annotations

import re

from scripts.release_verification.candidate.codec import positive_int
from scripts.acceptance.evidence.source import revision
from scripts.release_verification.candidate.locator import CANDIDATE_WORKFLOW_FILE
from scripts.release_verification.candidate.locator import CANDIDATE_WORKFLOW_PATH
from scripts.release_verification.candidate.inventory import MAX_CONTAINER_BYTES
from scripts.acceptance.evidence.source import MAX_OUTPUT
from scripts.acceptance.evidence.source import VerificationError
from scripts.release_verification.transport.github import GitHubClient
from scripts.release_verification.transport.values import object_value
from scripts.release_verification.transport.values import positive_id
from scripts.release_verification.candidate.observations import STAGE, WorkflowObservation, AttemptObservation, ArtifactObservation


# A run attempt reply embeds its head commit and both repositories; real replies
# were read within this bound.
_ATTEMPT_RESPONSE_LIMIT = 1 << 20


def _get(client: GitHubClient, endpoint: str, *, limit: int = MAX_OUTPUT) -> dict[str, object]:
    return object_value(client.json(endpoint, limit=limit), STAGE)


def _text(record: dict[str, object], key: str) -> str:
    value = record.get(key)
    if type(value) is not str:
        raise VerificationError("candidate_field_invalid", STAGE)
    return value


def _optional_text(record: dict[str, object], key: str) -> str | None:
    return None if record.get(key) is None else _text(record, key)


def _flag(record: dict[str, object], key: str) -> bool:
    value = record.get(key)
    if type(value) is not bool:
        raise VerificationError("candidate_field_invalid", STAGE)
    return value


def _nested_id(record: dict[str, object], key: str) -> int:
    return positive_id(object_value(record.get(key), STAGE).get("id"), STAGE)


def _observe_repository(client: GitHubClient, repository: str) -> int:
    record = _get(client, f"repos/{repository}")
    repository_id = positive_id(record.get("id"), STAGE)
    if _text(record, "full_name") != repository:
        raise VerificationError("candidate_repository_mismatch", STAGE)
    return repository_id


def _observe_workflow(client: GitHubClient, repository: str) -> WorkflowObservation:
    """The current descriptor of the canonical file; a recreated workflow has a new ID."""
    record = _get(client, f"repos/{repository}/actions/workflows/{CANDIDATE_WORKFLOW_FILE}")
    workflow = WorkflowObservation(id=positive_id(record.get("id"), STAGE), path=_text(record, "path"),
                                   state=_text(record, "state"))
    if workflow.path != CANDIDATE_WORKFLOW_PATH:
        raise VerificationError("candidate_workflow_mismatch", STAGE)
    return workflow


def _observe_artifact(client: GitHubClient, repository: str, artifact_id: int,
                      repository_id: int) -> tuple[ArtifactObservation, int]:
    record = _get(client, f"repos/{repository}/actions/artifacts/{artifact_id}")
    run = object_value(record.get("workflow_run"), STAGE)
    name, digest = _text(record, "name"), _text(record, "digest")
    matched = re.fullmatch(r"development-candidate-([1-9][0-9]*)-([1-9][0-9]*)", name)
    if matched is None or re.fullmatch(r"sha256:[0-9a-f]{64}", digest) is None:
        raise VerificationError("candidate_artifact_mismatch", STAGE)
    artifact = ArtifactObservation(
        id=positive_id(record.get("id"), STAGE), name=name,
        size=positive_int(record.get("size_in_bytes"), STAGE), sha256=digest[7:],
        run_id=positive_id(run.get("id"), STAGE), head_sha=revision(run.get("head_sha"), STAGE))
    repositories = (positive_id(run.get("repository_id"), STAGE),
                    positive_id(run.get("head_repository_id"), STAGE))
    if (artifact.id != artifact_id or int(matched[1]) != artifact.run_id
            or repositories != (repository_id, repository_id)):
        raise VerificationError("candidate_artifact_mismatch", STAGE)
    if _flag(record, "expired"):
        raise VerificationError("candidate_artifact_expired", STAGE)
    if artifact.size > MAX_CONTAINER_BYTES:
        raise VerificationError("candidate_artifact_too_large", STAGE)
    return artifact, int(matched[2])


def _observe_attempt(client: GitHubClient, repository: str, run_id: int, repository_id: int,
                     workflow: WorkflowObservation) -> AttemptObservation:
    endpoint = f"repos/{repository}/actions/runs/{run_id}"
    record = _get(client, endpoint, limit=_ATTEMPT_RESPONSE_LIMIT)
    attempt = AttemptObservation(
        run_id=positive_id(record.get("id"), STAGE),
        run_attempt=positive_id(record.get("run_attempt"), STAGE),
        workflow_id=positive_id(record.get("workflow_id"), STAGE),
        head_sha=revision(record.get("head_sha"), STAGE), path=_text(record, "path"),
        status=_optional_text(record, "status"), conclusion=_optional_text(record, "conclusion"))
    repositories = (_nested_id(record, "repository"), _nested_id(record, "head_repository"))
    if (attempt.run_id != run_id
            or repositories != (repository_id, repository_id)):
        raise VerificationError("candidate_attempt_mismatch", STAGE)
    if attempt.workflow_id != workflow.id or attempt.path.partition("@")[0] != workflow.path:
        raise VerificationError("candidate_workflow_mismatch", STAGE)
    return attempt
