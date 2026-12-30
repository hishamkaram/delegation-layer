"""Bind the published skill to its selected Git commit."""

from __future__ import annotations

from scripts.acceptance.evidence.source import MAX_OUTPUT
from scripts.acceptance.evidence.source import VerificationError
from scripts.acceptance.evidence.source import revision
from scripts.release_verification.published.skill import SKILL_SOURCE_PREFIX
from scripts.release_verification.published.skill import SkillManifest
from scripts.release_verification.published.skill import parse_tree_listing
from scripts.release_verification.published.skill import skill_file
from scripts.release_verification.ports import ConsumerPorts
from scripts.release_verification.transport.repeat import repeatable_read


_READ_SECONDS = 60
_TREE_FILTER = (
    '"truncated\\t" + (.truncated | tostring), '
    '(.tree[] | select(.path | startswith("' + SKILL_SOURCE_PREFIX + '")) '
    '| [.path, .type, .mode, .sha, ((.size // 0) | tostring)] | @tsv)'
)


def fetch_skill_manifest(
        ports: ConsumerPorts, receipt: dict, repo: str, commit: str,
        env: dict[str, str]) -> SkillManifest:
    """Derive the skill file set from the tagged commit and prove every blob's git hash."""
    commit = revision(commit, "skill-manifest")
    listing = repeatable_read(ports.run, receipt, "github-skill-tree", [
        "gh", "api", f"repos/{repo}/git/trees/{commit}?recursive=1", "--jq", _TREE_FILTER,
    ], env, budget=_READ_SECONDS)
    entries = parse_tree_listing(listing)
    files = []
    for index, entry in enumerate(entries):
        if entry.size > MAX_OUTPUT:
            raise VerificationError("skill_file_too_large", "skill-manifest")
        content = repeatable_read(ports.run, receipt, f"github-skill-blob-{index}", [
            "gh", "api", "--header", "Accept: application/vnd.github.raw+json",
            f"repos/{repo}/git/blobs/{entry.blob_sha}",
        ], env, budget=_READ_SECONDS)
        files.append(skill_file(entry, content))
    return SkillManifest(commit=commit, files=tuple(files))
