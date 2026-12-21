"""Request and bind generated GitHub notes to exact verification text."""

from __future__ import annotations

from pathlib import Path

from scripts.release_verification.publication.contract import Absent
from scripts.acceptance.evidence.source import VerificationError
from scripts.release_verification.transport.pages import MAX_RELEASE_PAGE_BYTES
from scripts.release_verification.transport.github import GitHubClient
from scripts.release_verification.publication.target import STAGE, _Target


def release_notes_endpoint(repo: str) -> str:
    """GitHub's generate-notes endpoint: a POST that only returns generated text and saves nothing."""
    return f"repos/{repo}/releases/generate-notes"


def _release_notes(client: GitHubClient, target: _Target, previous: str | Absent, work_directory: Path) -> object:
    """Generate notes for the merged commit since ``previous``, the latest tag the guard just checked.

    The range is pinned explicitly; it is left to GitHub only when no release is
    published. The reply is untrusted; ``release_text`` validates its body.
    """
    request: dict[str, object] = {"tag_name": target.tag, "target_commitish": target.merged_commit}
    if previous is not Absent.ABSENT:
        request["previous_tag_name"] = previous
    reply = client.json_body(release_notes_endpoint(target.repo), request, method="POST",
                             body_path=work_directory / "release-notes.json", limit=MAX_RELEASE_PAGE_BYTES)
    if not isinstance(reply, dict) or type(reply.get("name")) is not str:
        raise VerificationError("candidate_release_notes_invalid", STAGE)
    return reply.get("body")
