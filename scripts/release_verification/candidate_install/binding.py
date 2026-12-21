"""Tie every installer to its candidate input bytes."""

from __future__ import annotations

from scripts.acceptance.evidence.digests import sha
from scripts.release_verification.candidate_install.channels import CHANNEL_BREW
from scripts.release_verification.candidate_install.channels import CHANNEL_NPM
from scripts.release_verification.candidate_install.channels import CHANNEL_SHELL
from scripts.release_verification.candidate_install.channels import WITNESS_ROLE_KINDS
from scripts.release_verification.candidate_install.contract import CandidateInstallRequest
from scripts.release_verification.candidate.inventory import entry_limit
from scripts.acceptance.evidence.source import MAX_SOURCE_FILE
from scripts.acceptance.evidence.source import VerificationError
from scripts.release_verification.fingerprint import bounded_digest
from scripts.release_verification.published.registry import NPM_PACKAGE
from scripts.release_verification.published.comparison import compare_hashes
from scripts.release_verification.published.package import read_package
from scripts.release_verification.published.package import read_package_bytes


def _candidate_digests(request: CandidateInstallRequest) -> tuple[tuple[str, str], ...]:
    return tuple(
        (role, bounded_digest(path, entry_limit(WITNESS_ROLE_KINDS[role]), "candidate_file_invalid"))
        for role, path in request.files.roles())


def _installer_digest(request: CandidateInstallRequest) -> str:
    """The digest of the shell installer bytes; the caller keeps the file immutable while it runs."""
    return bounded_digest(request.installer, MAX_SOURCE_FILE, "candidate_file_invalid")


def _require_package_identity(request: CandidateInstallRequest) -> str:
    """The local tarball is the intended package and ships exactly the expected skill files.

    Returns the digest of the exact package bytes that were checked.
    """
    if request.files.package is None:
        raise VerificationError("candidate_package_missing", "verify-package")
    data = read_package_bytes(request.files.package)
    contents = read_package(data)
    if (contents.manifest.get("name") != NPM_PACKAGE
            or contents.manifest.get("version") != request.package_version()):
        raise VerificationError("npm_pack_manifest_mismatch", "verify-package")
    compare_hashes(request.skill_digests(), contents.skill_digests,
                   "npm_pack_skill_mismatch", "verify-package-skill")
    return sha(data)


def _installer_digests(request: CandidateInstallRequest, channels: tuple[str, ...],
                       candidate: tuple[tuple[str, str], ...]) -> dict[str, str]:
    """Observe, before any child, the installer bytes each selected channel executes.

    The npm channel executes the packaged installer, so its identity is the whole
    package, which must be the bytes the candidate file observation recorded.
    """
    installers = {}
    if CHANNEL_NPM in channels:
        installers[CHANNEL_NPM] = _require_package_identity(request)
        if installers[CHANNEL_NPM] != dict(candidate)["package"]:
            raise VerificationError("candidate_file_changed", "verify-candidate")
    if CHANNEL_SHELL in channels:
        installers[CHANNEL_SHELL] = _installer_digest(request)
    if CHANNEL_BREW in channels and "formula" not in dict(candidate):
        raise VerificationError("candidate_formula_missing", "validate-candidate")
    return installers
