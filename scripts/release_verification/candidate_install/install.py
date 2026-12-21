"""Coordinate candidate installation across explicitly selected channels."""

from __future__ import annotations

from pathlib import Path
import secrets

from scripts.acceptance.directories.operations import DirectoryOwner
from scripts.release_verification.host import platform_identity
from scripts.release_verification.receipt import remember_directory
from scripts.release_verification.candidate_install.channels import CHANNEL_BREW
from scripts.release_verification.candidate_install.channels import CHANNEL_NPM
from scripts.release_verification.candidate_install.channels import CHANNEL_SHELL
from scripts.release_verification.candidate_install.probe import BootstrapProbe
from scripts.release_verification.candidate_install.facts import CandidateInstallFacts
from scripts.release_verification.candidate_install.contract import CandidateInstallRequest
from scripts.release_verification.candidate_install.downloads import release_urls
from scripts.release_verification.candidate_install.contract import validate_request
from scripts.release_verification.candidate_install.brew import observe_brew_install
from scripts.release_verification.candidate_install.capabilities import require_brew_host
from scripts.acceptance.evidence.source import VerificationError
from scripts.release_verification.layout import ConsumerLayout
from scripts.release_verification.ports import ConsumerPorts
from scripts.release_verification.layout import prepare_layout
from scripts.release_verification.candidate_install import binding
from scripts.release_verification.candidate_install.binding import _candidate_digests, _installer_digest, _installer_digests
from scripts.release_verification.candidate_install.channel import _open_channel
from scripts.release_verification.candidate_install.shell import _install_shell
from scripts.release_verification.candidate_install.npm import _install_npm
from scripts.release_verification.candidate_install.observation import _observe


CHANNELS = (CHANNEL_SHELL, CHANNEL_NPM)


# Brew is observed only on explicit request, on a fresh disposable supported Homebrew host.
SUPPORTED_CHANNELS = (*CHANNELS, CHANNEL_BREW)


def open_workspace(*, owner: DirectoryOwner, parent: Path, receipt: dict) -> ConsumerLayout:
    """Create the one owned private workspace; the caller retains or removes it via the owner."""
    workspace = parent / f"delegation-layer-candidate-install-{secrets.token_hex(6)}"
    token = owner.create("candidate install workspace", workspace, parent)
    remember_directory(receipt, token)
    return prepare_layout(workspace.resolve())


def verify_candidate_install(
        request: CandidateInstallRequest, *, ports: ConsumerPorts, probe: BootstrapProbe, receipt: dict,
        layout: ConsumerLayout, info: dict[str, str],
        channels: tuple[str, ...] = CHANNELS, onboarding: bool = False) -> CandidateInstallFacts:
    """Install the candidate per channel and prove binaries, skill and default-path behavior.

    ``onboarding`` adds packed setup to this reusable observer; the production proof
    always enables it. Legacy distribution-only consumers can retain their narrower scope.
    ``probe`` runs each channel's installed default fixture turn only after that
    channel's selected layout and fresh default state matched; it is never skipped.
    ``info`` is the caller's expected platform; the facts record the observed host
    platform, and a mismatch is refused before any child. Raises VerificationError with
    the failing code; the caller must retain the workspace on every failure (a timed-out
    child keeps unresolved ownership). Tools a channel does not use are never required.
    """
    if (not channels or any(name not in SUPPORTED_CHANNELS for name in channels)
            or len(set(channels)) != len(channels)):
        raise VerificationError("candidate_channels_invalid", "validate-channels")
    validate_request(request)
    before = _candidate_digests(request)
    if onboarding and binding._require_package_identity(request) != dict(before).get("package"):
        raise VerificationError("candidate_file_changed", "verify-candidate")
    installers = _installer_digests(request, channels, before)
    actual = platform_identity()
    if (info.get("os"), info.get("arch")) != (actual["os"], actual["arch"]):
        raise VerificationError("candidate_platform_mismatch", "inspect-platform")
    if CHANNEL_BREW in channels:
        require_brew_host(actual["os"])
    urls = release_urls(request, actual)
    observed = []
    for name in channels:
        if name == CHANNEL_BREW:
            receipt["stage"] = "candidate-install-brew"
            observed.append(observe_brew_install(
                request, ports=ports, probe=probe, receipt=receipt, layout=layout, info=actual,
                onboarding=onboarding))
            continue
        channel = _open_channel(
            name, ports=ports, probe=probe, receipt=receipt, request=request, urls=urls, info=actual,
            layout=layout, installer_sha256=installers[name], onboarding=onboarding)
        receipt["stage"] = f"candidate-install-{name}"
        (_install_shell if name == CHANNEL_SHELL else _install_npm)(channel)
        observed.append(_observe(channel))
    if _candidate_digests(request) != before or (
            CHANNEL_SHELL in installers and _installer_digest(request) != installers[CHANNEL_SHELL]):
        raise VerificationError("candidate_file_changed", "verify-candidate")
    return CandidateInstallFacts(
        request.tag, before, tuple(observed), platform=(actual["os"], actual["arch"]))
