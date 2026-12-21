"""Require a complete release listing before deciding GitHub latest progression."""

from __future__ import annotations

from scripts.release_verification.publication.contract import Absent
from scripts.release_verification.publication.latest import require_latest_delivery
from scripts.acceptance.evidence.source import VerificationError
from scripts.release_verification.transport.pages import MAX_RELEASE_PAGE_BYTES
from scripts.release_verification.transport.github import GitHubClient
from scripts.release_verification.transport.pages import iter_releases
from scripts.release_verification.transport.values import object_value
from scripts.release_verification.publication.target import STAGE, _Target


def _require_latest(client: GitHubClient, target: _Target, *, published: bool) -> str | Absent:
    """Refuse unless the target advances GitHub's latest release, or, ``published``, already is it.

    ``published`` is ``decide_release``'s complete matching published release. The
    whole listing is read before any decision, so a late page fault still refuses.
    Return the checked latest tag, or ``Absent.ABSENT`` when no release is published.
    """
    stable = False
    for value in iter_releases(client, target.repo):
        row = object_value(value, STAGE)
        draft, prerelease = row.get("draft"), row.get("prerelease")
        if type(draft) is not bool or type(prerelease) is not bool:
            raise VerificationError("candidate_github_latest_invalid", STAGE)
        stable = stable or not (draft or prerelease)
    latest: str | Absent = Absent.ABSENT
    latest_tag: str | Absent = Absent.ABSENT
    if stable:
        row = object_value(client.json(f"repos/{target.repo}/releases/latest", limit=MAX_RELEASE_PAGE_BYTES),
                           STAGE)
        tag = row.get("tag_name")
        if (row.get("draft") is not False or row.get("prerelease") is not False or type(tag) is not str
                or not tag.startswith("v")):
            raise VerificationError("candidate_github_latest_invalid", STAGE)
        latest_tag, latest = tag, tag[1:]
    require_latest_delivery(version=target.version, latest_version=latest, resume_published=published)
    return latest_tag
