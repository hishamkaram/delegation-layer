"""Observe exact release IDs, complete assets and tag identity before acting."""

from __future__ import annotations

from dataclasses import dataclass

from scripts.release_verification.tag import resolve_release_identity
from scripts.release_verification.publication.contract import Absent
from scripts.release_verification.publication.release import ObservedRelease
from scripts.release_verification.publication.release import ReleaseAsset
from scripts.acceptance.evidence.source import HEX_SHA256
from scripts.acceptance.evidence.source import VerificationError
from scripts.release_verification.transport.pages import MAX_RELEASE_PAGE_BYTES
from scripts.release_verification.transport.github import GitHubClient
from scripts.release_verification.transport.pages import iter_release_assets
from scripts.release_verification.transport.values import object_value
from scripts.release_verification.transport.values import positive_id
from scripts.release_verification.publication.target import STAGE, _Target


# Tags sharing the candidate tag as a prefix; a longer listing is refused, never truncated.
MAX_TAG_REFS = 100


_TAG_REFS_LIMIT = 1 << 20


_DIGEST_PREFIX = "sha256:"


@dataclass(frozen=True)
class PreparedRelease:
    """The release ID and complete observation that one preparation or publication returned."""

    release_id: int
    observed: ObservedRelease

    def __post_init__(self) -> None:
        if (type(self.release_id) is not int or self.release_id <= 0
                or not isinstance(self.observed, ObservedRelease)):
            raise VerificationError("candidate_release_prepared_invalid", STAGE)


@dataclass(frozen=True)
class _Remote:
    """One complete read: the release (or its absence) and the tag's commit (or its absence)."""

    release_id: int | None
    release: ObservedRelease | Absent
    tag_commit: str | Absent


def _observe(client: GitHubClient, target: _Target) -> _Remote:
    """Read the tag, then find the release by its tag in the complete listing."""
    tag_commit = _observe_tag(client, target)
    try:
        row = client.release(target.repo, target.tag)
    except VerificationError as error:
        if not _release_not_found(error):
            raise
        return _Remote(release_id=None, release=Absent.ABSENT, tag_commit=tag_commit)
    return _observed(client, target, row, tag_commit)


def _observe_known(client: GitHubClient, target: _Target, release_id: int, *, conflict: str) -> _Remote:
    """Read the tag, then the known release by its ID; ``conflict`` names a listed other release.

    The complete listing may omit a release created moments ago, so only its exact
    not-found answer is tolerated; it is never a substitute for the read by ID.
    """
    positive_id(release_id, STAGE)
    tag_commit = _observe_tag(client, target)
    try:
        listed = client.release(target.repo, target.tag)
    except VerificationError as error:
        if not _release_not_found(error):
            raise
    else:
        if listed.get("id") != release_id:
            raise VerificationError(conflict, STAGE)
    row = object_value(client.json(f"repos/{target.repo}/releases/{release_id}",
                                   limit=MAX_RELEASE_PAGE_BYTES), STAGE)
    if positive_id(row.get("id"), STAGE) != release_id:
        raise VerificationError("candidate_release_identity_conflict", STAGE)
    return _observed(client, target, row, tag_commit)


def _release_not_found(error: VerificationError) -> bool:
    return (error.code, error.stage) == ("github_release_not_found", "github-release")


def _observed(client: GitHubClient, target: _Target, row: dict[str, object],
              tag_commit: str | Absent) -> _Remote:
    """Validate one release row, then read its complete asset listing."""
    release_id = positive_id(row.get("id"), STAGE)
    draft, prerelease = row.get("draft"), row.get("prerelease")
    commitish, body = row.get("target_commitish"), row.get("body")
    if (row.get("tag_name") != target.tag or type(draft) is not bool or type(prerelease) is not bool
            or type(commitish) is not str or type(body) is not str):
        raise VerificationError("candidate_release_row_invalid", STAGE)
    if tag_commit is Absent.ABSENT:
        if not draft:
            raise VerificationError("candidate_release_tag_missing", STAGE)
        named = commitish
    else:
        # A tag fixes the release commit; a published target_commitish may be a branch name.
        named = tag_commit
    observed = ObservedRelease(tag=target.tag, target_commit=named, draft=draft, prerelease=prerelease,
                               assets=_assets(client, target, release_id), body=body)
    return _Remote(release_id=release_id, release=observed, tag_commit=tag_commit)


def _observe_tag(client: GitHubClient, target: _Target) -> str | Absent:
    """Only a successful listing without the exact ref is absence; a present tag must name the merge."""
    ref = f"refs/tags/{target.tag}"
    rows = client.json(f"repos/{target.repo}/git/matching-refs/tags/{target.tag}", limit=_TAG_REFS_LIMIT)
    if not isinstance(rows, list) or len(rows) > MAX_TAG_REFS:
        raise VerificationError("candidate_tag_refs_invalid", STAGE)
    exact = 0
    for value in rows:
        name = object_value(value, STAGE).get("ref")
        if type(name) is not str or not name.startswith(ref):
            raise VerificationError("candidate_tag_refs_invalid", STAGE)
        exact += name == ref
    if exact > 1:
        raise VerificationError("candidate_tag_refs_invalid", STAGE)
    if exact == 0:
        return Absent.ABSENT
    commit = resolve_release_identity(target.repo, target.tag, client.receipt, client.environment)["commit_sha"]
    if commit != target.merged_commit:
        raise VerificationError("candidate_release_tag_mismatch", STAGE)
    return commit


def _assets(client: GitHubClient, target: _Target, release_id: int) -> tuple[ReleaseAsset, ...]:
    """Every listed asset, fully uploaded, uniquely identified and of its digest's exact size."""
    ids: set[int] = set()
    assets: list[ReleaseAsset] = []
    for value in iter_release_assets(client, target.repo, release_id):
        row = object_value(value, STAGE)
        asset_id = positive_id(row.get("id"), STAGE)
        name, size, digest = row.get("name"), row.get("size"), row.get("digest")
        if asset_id in ids:
            raise VerificationError("candidate_release_asset_duplicate", STAGE)
        ids.add(asset_id)
        if (type(name) is not str or type(size) is not int or size <= 0 or type(digest) is not str
                or not digest.startswith(_DIGEST_PREFIX)
                or HEX_SHA256.fullmatch(digest[len(_DIGEST_PREFIX):]) is None):
            raise VerificationError("candidate_release_asset_invalid", STAGE)
        if row.get("state") != "uploaded":
            raise VerificationError("candidate_release_asset_not_uploaded", STAGE)
        if name in target.files and target.files[name][0] != size:
            raise VerificationError("candidate_release_asset_conflict", STAGE)
        assets.append(ReleaseAsset(name=name, sha256=digest[len(_DIGEST_PREFIX):]))
    if len({asset.name for asset in assets}) != len(assets):
        raise VerificationError("candidate_release_asset_duplicate", STAGE)
    return tuple(assets)


def _prepared(remote: _Remote) -> PreparedRelease:
    if remote.release_id is None or isinstance(remote.release, Absent):
        raise VerificationError("candidate_release_not_prepared", STAGE)
    return PreparedRelease(release_id=remote.release_id, observed=remote.release)
