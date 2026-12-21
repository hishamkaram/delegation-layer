"""Install proof inputs, output isolation and the resolved bootstrap parent."""

from __future__ import annotations

from dataclasses import dataclass
import os
from pathlib import Path

from scripts.release_verification.candidate_install.channels import InstallChannel
from scripts.acceptance.evidence.source import VerificationError


STAGE = "prove-candidate-install"


# The operator-facing channel names; Homebrew is the contract's ``brew`` channel.
CHANNELS = {"shell": InstallChannel.SHELL, "npm": InstallChannel.NPM, "homebrew": InstallChannel.BREW}


@dataclass(frozen=True)
class ProofRequest:
    """One invocation: an artifact ID, channel, output directory and source checkout.

    ``bootstrap_parent`` is an existing directory short enough to hold the bootstrap probe's
    isolated HOME and its private supervisor endpoint; None selects the operator's HOME.
    ``bootstrap_cpu_guard`` selects CPU admission for that fixture task; memory remains enabled.
    """

    artifact_id: int
    channel: InstallChannel
    output_dir: Path
    checkout: Path
    repository: str = "hishamkaram/delegation-layer"
    github_auth: str = "environment"
    bootstrap_parent: Path | None = None
    bootstrap_cpu_guard: bool = True


def require_output_dir(request: ProofRequest) -> None:
    """Refuse, before anything is created, an output directory this invocation cannot own alone."""
    output, checkout = request.output_dir, request.checkout.resolve()
    if not output.is_absolute() or ".." in output.parts:
        raise VerificationError("candidate_install_output_invalid", STAGE)
    if os.path.lexists(output):
        raise VerificationError("candidate_install_output_exists", STAGE)
    resolved = output.parent.resolve() / output.name
    if resolved.is_relative_to(checkout) or checkout.is_relative_to(resolved):
        raise VerificationError("candidate_install_output_overlap", STAGE)


def require_bootstrap_parent(request: ProofRequest) -> Path:
    """Resolve, once and before anything is created, the existing parent of the bootstrap root.

    The directory owner that creates the root below it repeats its own identity checks.
    """
    selected = Path.home() if request.bootstrap_parent is None else request.bootstrap_parent
    if not selected.is_absolute() or ".." in selected.parts:
        raise VerificationError("candidate_install_bootstrap_parent_invalid", STAGE)
    try:
        parent = selected.resolve(strict=True)
    except (OSError, RuntimeError):
        raise VerificationError("candidate_install_bootstrap_parent_invalid", STAGE) from None
    if not parent.is_dir():
        raise VerificationError("candidate_install_bootstrap_parent_invalid", STAGE)
    return parent
