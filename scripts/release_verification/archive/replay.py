"""Match current distribution files and selected binaries to their archived evidence."""

from __future__ import annotations

from pathlib import Path
import re

from scripts.release_verification.executables import inspect_binaries
from scripts.release_verification.installation import BINARIES
from scripts.release_verification.contract import MAX_ARCHIVE
from scripts.acceptance.evidence.source import MAX_OUTPUT
from scripts.acceptance.evidence.source import VerificationError
from scripts.release_verification.contract import expected_archive
from scripts.release_verification.fingerprint import bounded_digest


def _verify_archived_artifact(
        archived: dict, info: dict[str, str], tag: str,
        assets: Path, extracted: Path) -> dict:
    artifact = archived.get("artifact")
    archive_name = expected_archive(info, tag)
    archive_file, checksum_file = assets / archive_name, assets / "checksums.txt"
    if (not isinstance(artifact, dict)
            or not re.fullmatch(r"[0-9a-f]{64}", str(artifact.get("archive_sha256", "")))
            or not re.fullmatch(r"[0-9a-f]{64}", str(artifact.get("checksums_sha256", "")))
            or artifact.get("archive_name") != archive_name
            or archive_file.is_symlink() or checksum_file.is_symlink()
            or Path(str(artifact.get("archive_path", ""))).resolve() != archive_file.resolve()
            or Path(str(artifact.get("checksums_path", ""))).resolve() != checksum_file.resolve()
            or Path(str(artifact.get("extraction_path", ""))).resolve() != extracted.resolve()
            or not archive_file.is_file() or not checksum_file.is_file()
            or bounded_digest(archive_file, MAX_ARCHIVE, "archive_too_large")
            != artifact.get("archive_sha256")
            or bounded_digest(checksum_file, MAX_OUTPUT, "checksum_file_too_large")
            != artifact.get("checksums_sha256")):
        raise VerificationError("archive_receipt_invalid", "validate-archive-receipt")
    return artifact


def _verify_archived_binaries(
        archived: dict, receipt: dict, extracted: Path, package_version: str) -> dict:
    if archived.get("executable_representation", "installed-paths-v1") != "installed-paths-v1":
        raise VerificationError("archive_receipt_invalid", "validate-binary-identity")
    current = inspect_binaries(extracted, receipt)
    old_binaries = archived.get("binaries")
    if not isinstance(old_binaries, dict) or set(old_binaries) != set(BINARIES):
        raise VerificationError("archive_receipt_invalid", "validate-binary-identity")
    for name, path in current.items():
        previous = old_binaries[name]
        if not isinstance(previous, dict) or previous.get("path") != str(path):
            raise VerificationError("release_binary_identity_changed", "validate-binary-identity")
        if "version" in previous:
            receipt["binaries"][name]["version"] = previous["version"]
    build = archived.get("delegate_build_identity")
    if not isinstance(build, dict) or build.get("version") != package_version:
        raise VerificationError("archive_receipt_invalid", "validate-build-identity")
    return build
