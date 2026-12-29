"""Resolve the selected GitHub release tag through a bounded annotated tag chain."""

from __future__ import annotations

from scripts.acceptance.evidence.source import command
from scripts.acceptance.evidence.source import REVISION_RE
from scripts.acceptance.evidence.source import VerificationError
from scripts.release_verification.transport.repeat import repeatable_read


def resolve_release_identity(repo: str, tag: str, receipt: dict, env: dict[str, str]) -> dict[str, str]:
    ref = f"refs/tags/{tag}"
    raw = repeatable_read(command, receipt, "github-release-ref", [
        "gh", "api", f"repos/{repo}/git/ref/tags/{tag}",
        "--jq", ".ref + \"\\t\" + .object.type + \"\\t\" + .object.sha",
    ], env, budget=30)
    try:
        observed_ref, object_type, object_sha = raw.decode("ascii").strip().split("\t")
    except (UnicodeError, ValueError):
        raise VerificationError("release_ref_invalid", "resolve-release-identity") from None
    if observed_ref != ref or not REVISION_RE.fullmatch(object_sha):
        raise VerificationError("release_ref_invalid", "resolve-release-identity")
    depth = 0
    while object_type == "tag":
        depth += 1
        if depth > 3:
            raise VerificationError("release_tag_chain_too_deep", "resolve-release-identity")
        raw = repeatable_read(command, receipt, "github-release-tag-object", [
            "gh", "api", f"repos/{repo}/git/tags/{object_sha}",
            "--jq", ".object.type + \"\\t\" + .object.sha",
        ], env, budget=30)
        try:
            object_type, object_sha = raw.decode("ascii").strip().split("\t")
        except (UnicodeError, ValueError):
            raise VerificationError("release_tag_object_invalid", "resolve-release-identity") from None
        if not REVISION_RE.fullmatch(object_sha):
            raise VerificationError("release_tag_object_invalid", "resolve-release-identity")
    if object_type != "commit":
        raise VerificationError("release_commit_invalid", "resolve-release-identity")
    return {"repository": repo, "tag": tag, "ref": ref, "commit_sha": object_sha}
