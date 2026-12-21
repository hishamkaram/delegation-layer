"""Observe the tap tree and validate GitHub formula write acknowledgements."""

from __future__ import annotations

import re

from scripts.release_verification.candidate.inventory import ArtifactKind
from scripts.release_verification.candidate.inventory import entry_limit
from scripts.release_verification.publication.contract import Absent
from scripts.release_verification.publication.formula import TapFormula
from scripts.acceptance.evidence.source import VerificationError
from scripts.release_verification.transport.github import GitHubClient
from scripts.release_verification.transport.values import object_value


STAGE = "deliver-candidate-tap"


FORMULA_PATH = "Formula/delegation-layer.rb"


_GIT_OBJECT_RE = re.compile(r"^[0-9a-f]{40}$")


# A complete recursive listing of the small tap repository; a larger reply refuses.
_TREE_LISTING_LIMIT = 4 << 20


_REGULAR_FILE_MODE = "100644"


def _observe(client: GitHubClient, repository: str, branch: str) -> TapFormula | Absent:
    """The branch's formula file, or ABSENT only from a complete listing without its path."""
    listing = object_value(client.json(f"repos/{repository}/git/trees/{branch}?recursive=1",
                                       limit=_TREE_LISTING_LIMIT), STAGE)
    if listing.get("truncated") is not False:
        raise VerificationError("candidate_tap_tree_truncated", STAGE)
    tree = listing.get("tree")
    if not isinstance(tree, list):
        raise VerificationError("candidate_tap_tree_invalid", STAGE)
    paths: set[str] = set()
    selected: dict[str, object] | None = None
    for item in tree:
        record = object_value(item, STAGE)
        path = record.get("path")
        if not isinstance(path, str) or path in paths:
            raise VerificationError("candidate_tap_tree_invalid", STAGE)
        paths.add(path)
        if path == FORMULA_PATH:
            selected = record
    if selected is None:
        return Absent.ABSENT
    blob_sha = selected.get("sha")
    if (selected.get("mode") != _REGULAR_FILE_MODE or selected.get("type") != "blob"
            or not isinstance(blob_sha, str) or _GIT_OBJECT_RE.fullmatch(blob_sha) is None):
        raise VerificationError("candidate_tap_formula_not_regular", STAGE)
    content = client.raw_blob(repository, blob_sha, limit=entry_limit(ArtifactKind.HOMEBREW_FORMULA))
    return TapFormula(content=content, blob_sha=blob_sha)


def _require_acknowledged(reply: object, expected_blob: str) -> None:
    """Accept only the exact file content and a well-formed commit identity."""
    content = reply.get("content") if isinstance(reply, dict) else None
    commit = reply.get("commit") if isinstance(reply, dict) else None
    commit_sha = commit.get("sha") if isinstance(commit, dict) else None
    if (not isinstance(content, dict) or content.get("path") != FORMULA_PATH or content.get("type") != "file"
            or content.get("sha") != expected_blob or not isinstance(commit_sha, str)
            or _GIT_OBJECT_RE.fullmatch(commit_sha) is None):
        raise VerificationError("candidate_tap_ack_invalid", STAGE)
