"""Supported channels and the exact witness artifacts each one consumes."""

from __future__ import annotations

from dataclasses import dataclass
from enum import Enum

from scripts.release_verification.candidate.inventory import ArtifactKind


class InstallChannel(Enum):
    SHELL = "shell"
    NPM = "npm"
    BREW = "brew"


CHANNEL_SHELL = InstallChannel.SHELL.value


CHANNEL_NPM = InstallChannel.NPM.value


CHANNEL_BREW = InstallChannel.BREW.value


# The candidate manifest kind of each witness file role.
WITNESS_ROLE_KINDS = {
    "archive": ArtifactKind.ARCHIVE, "checksums": ArtifactKind.CHECKSUMS,
    "package": ArtifactKind.NPM_PACKAGE, "formula": ArtifactKind.HOMEBREW_FORMULA,
}


INSTALLER_REPO_PATH = "install.sh"


@dataclass(frozen=True)
class ChannelRule:
    """The exact artifact kinds a channel consumes and how its installer is bound.

    ``installer_kind`` is None when the installer is the source commit's
    install.sh; ``fetches_release`` is whether the installer requests the
    release archive and checksums URLs.
    """

    consumed: frozenset[ArtifactKind]
    installer_kind: ArtifactKind | None
    fetches_release: bool


CHANNEL_RULES = {
    InstallChannel.SHELL: ChannelRule(
        frozenset({ArtifactKind.ARCHIVE, ArtifactKind.CHECKSUMS, ArtifactKind.NPM_PACKAGE}), None, True),
    InstallChannel.NPM: ChannelRule(
        frozenset({ArtifactKind.ARCHIVE, ArtifactKind.CHECKSUMS, ArtifactKind.NPM_PACKAGE}),
        ArtifactKind.NPM_PACKAGE, True),
    InstallChannel.BREW: ChannelRule(
        frozenset({ArtifactKind.ARCHIVE, ArtifactKind.HOMEBREW_FORMULA, ArtifactKind.NPM_PACKAGE}),
        ArtifactKind.HOMEBREW_FORMULA, False),
}
