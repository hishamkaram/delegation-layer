"""Observed installer and bootstrap facts emitted to an install receipt."""

from __future__ import annotations

from dataclasses import dataclass

from scripts.release_verification.installation import InstalledExecutables
from scripts.release_verification.candidate_install.downloads import RequestRecord
from scripts.release_verification.candidate_install.probe import BootstrapObservation


@dataclass(frozen=True)
class InstallObservation:
    """Compact, secret-free facts of one installation channel.

    ``installer_sha256`` is the digest of the installer bytes this channel
    executed; channels of one run may execute different installers.
    ``bootstrap`` is the channel's installed default fixture turn.
    """

    channel: str
    requests: tuple[RequestRecord, ...]
    binaries: InstalledExecutables
    skill_files: int
    delegate_version: str
    default_state: tuple[str, str, str]
    bootstrap: BootstrapObservation
    installer_sha256: str | None = None
    onboarding: dict[str, object] | None = None


@dataclass(frozen=True)
class CandidateInstallFacts:
    """The observations of one install run; ``platform`` is the (os, arch) of the installing host."""

    tag: str
    candidate_files: tuple[tuple[str, str], ...]
    installs: tuple[InstallObservation, ...]
    platform: tuple[str, str] | None = None

    def to_record(self) -> dict:
        return {
            "tag": self.tag,
            "platform": None if self.platform is None else {"os": self.platform[0], "arch": self.platform[1]},
            "candidate_files": dict(self.candidate_files),
            "installs": [
                {
                    "channel": item.channel,
                    "installer_sha256": item.installer_sha256,
                    "requests": [{"outcome": r.outcome, "url": r.url} for r in item.requests],
                    "binaries": item.binaries.to_record(),
                    "skill_files": item.skill_files,
                    "delegate_version": item.delegate_version,
                    "default_state": list(item.default_state),
                    "bootstrap": item.bootstrap.to_record(),
                    "onboarding": item.onboarding,
                }
                for item in self.installs
            ],
        }
