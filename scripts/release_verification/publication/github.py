"""Prepare draft assets and publish the same observed GitHub release."""

from __future__ import annotations

from collections.abc import Mapping
from pathlib import Path

from scripts.release_verification.tag import resolve_release_identity
from scripts.release_verification.candidate.observations import CandidateArtifact
from scripts.release_verification.publication.contract import Absent
from scripts.release_verification.publication.contract import ReleaseSubject
from scripts.release_verification.publication.release import decide_release
from scripts.release_verification.publication.body import release_text
from scripts.acceptance.evidence.source import VerificationError
from scripts.release_verification.transport.pages import MAX_RELEASE_PAGE_BYTES
from scripts.release_verification.transport.github import GitHubClient
from scripts.release_verification.ports import ConsumerPorts
from scripts.release_verification.publication.target import STAGE, _Target, _target
from scripts.release_verification.publication.observation import PreparedRelease, _observe, _observe_known, _prepared
from scripts.release_verification.publication.payload import _canonical_directory, _require_artifact, _require_payload_file
from scripts.release_verification.publication.progression import _require_latest
from scripts.release_verification.publication.notes import _release_notes


# One upload streams at most one archive of the manifest's largest accepted size.
UPLOAD_TIMEOUT = 600


def prepare_release_assets(promotion: ReleaseSubject, artifact: CandidateArtifact, *,
                           client: GitHubClient, ports: ConsumerPorts, work_directory: Path,
                           resume_published: bool = False) -> PreparedRelease:
    """Create the draft when needed and upload only missing payload files; never tag or publish."""
    target = _target(promotion)
    _require_artifact(promotion, artifact, target, work_directory)
    remote = _observe(client, target)
    plan = decide_release(promotion=promotion, observed=remote.release, resume_published=resume_published)
    latest = _require_latest(client, target, published=plan.complete)
    if plan.complete:
        return _prepared(remote)
    if plan.create_draft:
        body = release_text(_release_notes(client, target, latest, work_directory), promotion)
        created = _create_draft(client, target, body, work_directory)
        remote = _observe_known(client, target, created, conflict="candidate_release_draft_unconfirmed")
        plan = decide_release(promotion=promotion, observed=remote.release,
                              resume_published=resume_published)
    known = _prepared(remote)
    for name in plan.upload:
        _require_payload_file(artifact.payload, name, target.files[name])
        ports.run(client.receipt, "candidate-release-upload",
                  ["gh", "release", "upload", target.tag, name, "--repo", target.repo],
                  client.environment, timeout=UPLOAD_TIMEOUT, cwd=artifact.payload)
    final = _observe_known(client, target, known.release_id, conflict="candidate_release_upload_unconfirmed")
    plan = decide_release(promotion=promotion, observed=final.release, resume_published=resume_published)
    if plan.create_draft or plan.upload:
        raise VerificationError("candidate_release_upload_unconfirmed", STAGE)
    return _prepared(final)


def publish_prepared_release(promotion: ReleaseSubject, prepared: PreparedRelease, *,
                             client: GitHubClient, work_directory: Path,
                             resume_published: bool = False) -> PreparedRelease:
    """Create the absent tag at the merged commit, then publish the same complete draft once."""
    target = _target(promotion)
    if not isinstance(prepared, PreparedRelease):
        raise VerificationError("candidate_release_prepared_invalid", STAGE)
    _canonical_directory(work_directory)
    remote = _observe_known(client, target, prepared.release_id, conflict="candidate_release_not_prepared")
    plan = decide_release(promotion=promotion, observed=remote.release, resume_published=resume_published)
    # A fresh read right before the tag and publication: a release published meanwhile is never overtaken.
    _require_latest(client, target, published=plan.complete)
    if plan.complete:
        return _prepared(remote)
    if plan.create_draft or plan.upload:
        raise VerificationError("candidate_release_not_prepared", STAGE)
    if remote.tag_commit is Absent.ABSENT:
        _create_tag(client, target, work_directory)
    _acknowledged(client.json_body(
        f"repos/{target.repo}/releases/{prepared.release_id}", {"draft": False, "make_latest": "true"},
        method="PATCH", body_path=work_directory / "release-publish.json", limit=MAX_RELEASE_PAGE_BYTES),
        {"id": prepared.release_id, "tag_name": target.tag, "draft": False, "prerelease": False,
         "body": _prepared(remote).observed.body})
    final = _observe_known(client, target, prepared.release_id,
                           conflict="candidate_release_publish_unconfirmed")
    plan = decide_release(promotion=promotion, observed=final.release, resume_published=resume_published)
    if not plan.complete:
        raise VerificationError("candidate_release_publish_unconfirmed", STAGE)
    return _prepared(final)


def _acknowledged(reply: object, expected: Mapping[str, object]) -> int:
    """Accept only a reply object whose named fields equal the request; return its release ID."""
    if not isinstance(reply, dict) or any(type(reply.get(key)) is not type(value) or reply.get(key) != value
                                          for key, value in expected.items()):
        raise VerificationError("candidate_release_ack_invalid", STAGE)
    identifier = reply.get("id")
    if type(identifier) is not int or identifier <= 0:
        raise VerificationError("candidate_release_ack_invalid", STAGE)
    return identifier


def _create_draft(client: GitHubClient, target: _Target, body: str, work_directory: Path) -> int:
    request: dict[str, object] = {"tag_name": target.tag, "target_commitish": target.merged_commit,
                                  "name": target.tag, "draft": True, "prerelease": False, "body": body}
    reply = client.json_body(f"repos/{target.repo}/releases", request, method="POST",
                             body_path=work_directory / "release-draft.json", limit=MAX_RELEASE_PAGE_BYTES)
    return _acknowledged(reply, request)


def _create_tag(client: GitHubClient, target: _Target, work_directory: Path) -> None:
    """Create the lightweight tag once at the merged commit; never update or force a ref."""
    ref = f"refs/tags/{target.tag}"
    reply = client.json_body(f"repos/{target.repo}/git/refs", {"ref": ref, "sha": target.merged_commit},
                             method="POST", body_path=work_directory / "tag-ref.json")
    created = reply.get("object") if isinstance(reply, dict) else None
    if (not isinstance(reply, dict) or reply.get("ref") != ref or not isinstance(created, dict)
            or created.get("type") != "commit" or created.get("sha") != target.merged_commit):
        raise VerificationError("candidate_tag_ack_invalid", STAGE)
    identity = resolve_release_identity(target.repo, target.tag, client.receipt, client.environment)
    if identity["commit_sha"] != target.merged_commit:
        raise VerificationError("candidate_release_tag_mismatch", STAGE)
