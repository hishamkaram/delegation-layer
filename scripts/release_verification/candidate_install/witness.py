"""Resolve candidate installer source and the files required by one channel."""

from __future__ import annotations

import os
from pathlib import Path

from scripts.acceptance.evidence.source import child_environment
from scripts.release_verification.candidate_install.channels import CHANNEL_RULES
from scripts.release_verification.candidate_install.channels import INSTALLER_REPO_PATH
from scripts.release_verification.candidate_install.channels import WITNESS_ROLE_KINDS
from scripts.release_verification.candidate_install.contract import CandidateFiles
from scripts.release_verification.candidate_install.channels import InstallChannel
from scripts.release_verification.candidate.inventory import ArtifactKind
from scripts.release_verification.candidate.manifest import CandidateManifest
from scripts.acceptance.evidence.source import read_regular_blobs


def installer_source(receipt: dict, *, checkout: Path, manifest: CandidateManifest) -> bytes:
    """The exact install.sh blob of the manifest source commit; a missing object is a refusal."""
    return read_regular_blobs(receipt, child_environment(os.environ), repository=checkout,
                              tree=manifest.source.commit, paths=(INSTALLER_REPO_PATH,))[INSTALLER_REPO_PATH]


def channel_files(manifest: CandidateManifest, payload: Path, channel: InstallChannel,
                  platform: tuple[str, str]) -> CandidateFiles:
    """Exactly the payload files the channel consumes; the archive is the host platform's."""
    def path(kind: ArtifactKind) -> Path:
        entry = (manifest.archive(*platform) if kind is ArtifactKind.ARCHIVE
                 else next(item for item in manifest.artifacts if item.kind is kind))
        return payload / entry.path
    consumed = CHANNEL_RULES[channel].consumed
    return CandidateFiles(**{role: path(kind) for role, kind in WITNESS_ROLE_KINDS.items() if kind in consumed})
