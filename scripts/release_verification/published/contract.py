"""Published-channel requests and archive facts."""

from __future__ import annotations

from dataclasses import dataclass
from pathlib import Path

from scripts.release_verification.installation import InstalledExecutables


CHANNELS = ("npm", "homebrew")


@dataclass(frozen=True)
class PublishedRequest:
    channel: str
    tag: str
    repo: str
    source_revision: str
    archive_receipt: Path
    extract_dir: Path
    receipt: Path
    github_auth: str = "environment"


@dataclass(frozen=True)
class ArchiveFacts:
    """Verified release/archive provenance and the extracted installation selection."""

    tag: str
    package_version: str
    release_commit: str
    archive_sha256: str
    binaries: InstalledExecutables
