"""Unique npm destinations for the manifest and verified skill tree."""

from __future__ import annotations

from dataclasses import dataclass, field
from pathlib import PurePosixPath
import unicodedata

from scripts.acceptance.evidence.source import VerificationError
from scripts.release_verification.published.skill import SKILL_SOURCE_PREFIX
from scripts.release_verification.published.skill import safe_skill_path


MANIFEST = PurePosixPath("package.json")
SKILL_ROOT = PurePosixPath(SKILL_SOURCE_PREFIX)
_PACKED_SKILL = "package/" + SKILL_SOURCE_PREFIX


def _key(part: str) -> str:
    # Conservative portable screening, independent of the extraction volume.
    return unicodedata.normalize("NFC", part.casefold())


@dataclass
class _Entry:
    spelling: str
    directory: bool
    children: dict[str, _Entry] = field(default_factory=dict)


class EvidenceDestinations:
    """One archive owns one spelling and file kind per protected path component."""

    def __init__(self) -> None:
        self._root = _Entry("", True)

    def claim(self, name: str, *, directory: bool) -> PurePosixPath | None:
        # npm strips one component before resolving "." and repeated separators.
        path = PurePosixPath(name.partition("/")[2].lstrip("/"))
        parts = path.parts
        if not parts:
            return None
        if _key(parts[0]) == MANIFEST.name:
            if name != "package/" + MANIFEST.name or directory:
                raise VerificationError("npm_pack_member_invalid", "npm-pack")
        else:
            prefix = parts[:len(SKILL_ROOT.parts)]
            expected = SKILL_ROOT.parts[:len(prefix)]
            if tuple(map(_key, prefix)) != expected:
                return None
            if not directory:
                if not name.startswith(_PACKED_SKILL):
                    raise VerificationError("npm_pack_member_invalid", "npm-pack")
                safe_skill_path(name[len(_PACKED_SKILL):])
            if prefix != expected or name != "package/" + path.as_posix():
                raise VerificationError("npm_pack_member_invalid", "npm-pack")

        current = self._root
        for index, part in enumerate(parts):
            key = _key(part)
            is_directory = directory or index < len(parts) - 1
            child = current.children.get(key)
            if child is None:
                child = current.children[key] = _Entry(part, is_directory)
            elif not (child.directory and is_directory and child.spelling == part):
                raise VerificationError("npm_pack_member_invalid", "npm-pack")
            current = child
        return None if directory else path
