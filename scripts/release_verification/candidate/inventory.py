"""Expected candidate payload paths, artifact kinds and byte budgets."""

from __future__ import annotations

from enum import Enum

from scripts.release_verification.contract import MAX_ARCHIVE
from scripts.acceptance.evidence.source import MAX_OUTPUT
from scripts.release_verification.contract import expected_archive
from scripts.release_verification.published.registry import MAX_PACKAGE


# Development builds always produce these four native archives.
PLATFORMS = (("Darwin", "amd64"), ("Darwin", "arm64"), ("Linux", "amd64"), ("Linux", "arm64"))


# The candidate payload holds the manifest beside the seven inventory files.
MANIFEST_PATH = "candidate-manifest.json"


CHECKSUMS_PATH = "checksums.txt"


HOMEBREW_FORMULA_PATH = "delegation-layer.rb"


class ArtifactKind(Enum):
    ARCHIVE = "archive"
    CHECKSUMS = "checksums"
    NPM_PACKAGE = "npm-package"
    HOMEBREW_FORMULA = "homebrew-formula"


# Each kind is bounded by the reader that consumes it, so no inventory entry can
# describe a file its own consumer would refuse.
_ENTRY_LIMITS = {
    ArtifactKind.ARCHIVE: MAX_ARCHIVE,
    ArtifactKind.NPM_PACKAGE: MAX_PACKAGE,
    ArtifactKind.CHECKSUMS: MAX_OUTPUT,
    ArtifactKind.HOMEBREW_FORMULA: MAX_OUTPUT,
}


def entry_limit(kind: ArtifactKind) -> int:
    """Return the largest byte size an inventory entry of this kind may have."""
    return _ENTRY_LIMITS[kind]


# One member per native archive, one per other artifact kind, and the manifest.
PAYLOAD_MEMBER_COUNT = (len(PLATFORMS) + sum(1 for kind in ArtifactKind if kind is not ArtifactKind.ARCHIVE)
                        + 1)


# A generous resource budget for the hosted container of one payload: every member
# is allowed the largest entry size, leaving ample header and compression slack.
# It bounds what a loader accepts to fetch; it is not a proof that a ZIP fits.
MAX_CONTAINER_BYTES = PAYLOAD_MEMBER_COUNT * MAX_ARCHIVE


def npm_package_path(version: str) -> str:
    return f"delegation-layer-{version}.tgz"


def expected_inventory(version: str) -> tuple[tuple[str, ArtifactKind, str | None, str | None], ...]:
    """Return the exact (path, kind, os, arch) inventory, sorted by path."""
    tag = "v" + version
    entries: list[tuple[str, ArtifactKind, str | None, str | None]] = [
        (expected_archive({"os": os_name, "arch": arch}, tag), ArtifactKind.ARCHIVE, os_name, arch)
        for os_name, arch in PLATFORMS]
    entries.extend((
        (CHECKSUMS_PATH, ArtifactKind.CHECKSUMS, None, None),
        (npm_package_path(version), ArtifactKind.NPM_PACKAGE, None, None),
        (HOMEBREW_FORMULA_PATH, ArtifactKind.HOMEBREW_FORMULA, None, None),
    ))
    return tuple(sorted(entries, key=lambda entry: entry[0]))


def payload_paths(version: str) -> tuple[str, ...]:
    """Return the sorted flat names of the uploaded payload: the inventory and its manifest."""
    return tuple(sorted([path for path, _kind, _os, _arch in expected_inventory(version)] + [MANIFEST_PATH]))
