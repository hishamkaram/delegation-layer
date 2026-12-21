"""Safe skill source paths and exact Git tree and blob identity."""

from __future__ import annotations

from dataclasses import dataclass
import hashlib
import re

from scripts.acceptance.evidence.source import VerificationError


SKILL_SOURCE_PREFIX = "skills/agent-integration/"


MAX_SKILL_FILES = 256


_SKILL_MODES = frozenset({"100644", "100755"})


@dataclass(frozen=True)
class TreeEntry:
    path: str
    blob_sha: str
    size: int


@dataclass(frozen=True)
class SkillFile:
    path: str
    blob_sha: str
    sha256: str


@dataclass(frozen=True)
class SkillManifest:
    """Skill files of the tagged commit; the file set is derived, never counted."""

    commit: str
    files: tuple[SkillFile, ...]

    def digests(self) -> dict[str, str]:
        return {item.path: item.sha256 for item in self.files}


def git_blob_sha(data: bytes) -> str:
    return hashlib.sha1(b"blob %d\0" % len(data) + data, usedforsecurity=False).hexdigest()


def safe_skill_path(relative: str) -> str:
    parts = relative.split("/")
    if (not relative or relative.startswith("/") or "\\" in relative or "\0" in relative
            or any(part in {"", ".", ".."} for part in parts)):
        raise VerificationError("skill_source_entry_invalid", "skill-manifest")
    return relative


def parse_tree_listing(raw: bytes) -> tuple[TreeEntry, ...]:
    try:
        lines = raw.decode("utf-8").splitlines()
    except UnicodeError:
        raise VerificationError("skill_tree_invalid", "skill-manifest") from None
    if not lines or lines[0] != "truncated\tfalse":
        raise VerificationError("skill_tree_truncated", "skill-manifest")
    entries: list[TreeEntry] = []
    for line in lines[1:]:
        fields = line.split("\t")
        if len(fields) != 5 or not fields[0].startswith(SKILL_SOURCE_PREFIX):
            raise VerificationError("skill_tree_invalid", "skill-manifest")
        path, kind, mode, blob_sha, size = fields
        if kind == "tree":
            continue
        if (kind != "blob" or mode not in _SKILL_MODES
                or not re.fullmatch(r"[0-9a-f]{40}", blob_sha) or not size.isdigit()):
            raise VerificationError("skill_source_entry_invalid", "skill-manifest")
        entries.append(TreeEntry(
            safe_skill_path(path[len(SKILL_SOURCE_PREFIX):]), blob_sha, int(size)))
    names = [entry.path for entry in entries]
    if (not entries or len(entries) > MAX_SKILL_FILES or len(set(names)) != len(names)
            or "SKILL.md" not in names):
        raise VerificationError("skill_tree_invalid", "skill-manifest")
    return tuple(sorted(entries, key=lambda entry: entry.path))


def skill_file(entry: TreeEntry, content: bytes) -> SkillFile:
    if len(content) != entry.size or git_blob_sha(content) != entry.blob_sha:
        raise VerificationError("skill_blob_mismatch", "skill-manifest")
    return SkillFile(entry.path, entry.blob_sha, hashlib.sha256(content).hexdigest())
