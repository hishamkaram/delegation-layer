"""Validate package metadata and npm pack output."""

from __future__ import annotations

import json

from scripts.release_verification.candidate.codec import VERSION_RE
from scripts.acceptance.evidence.source import text
from scripts.release_verification.candidate.inventory import npm_package_path
from scripts.acceptance.evidence.source import VerificationError
from scripts.release_verification.candidate_build.plan import STAGE, BuildRequest


PACKAGE_NAME = "delegation-layer"


def package_version(package_json: bytes) -> str:
    try:
        value = json.loads(package_json)
    except ValueError:
        raise VerificationError("package_json_invalid", STAGE) from None
    if not isinstance(value, dict) or value.get("name") != PACKAGE_NAME:
        raise VerificationError("package_name_mismatch", STAGE)
    return text(value.get("version"), VERSION_RE, STAGE)


def require_package_version(package_json: bytes, request: BuildRequest) -> None:
    if package_version(package_json) != request.version:
        raise VerificationError("package_version_mismatch", STAGE)


def packed_filename(output: bytes, version: str) -> str:
    """Return the single tarball name `npm pack --json` reports for this version."""
    try:
        value = json.loads(output)
    except ValueError:
        raise VerificationError("npm_pack_output_invalid", STAGE) from None
    keyed = False
    if isinstance(value, list) and len(value) == 1:
        entry = value[0]
    elif isinstance(value, dict) and set(value) == {PACKAGE_NAME}:
        keyed = True
        entry = value[PACKAGE_NAME]
    else:
        raise VerificationError("npm_pack_output_invalid", STAGE)
    expected = npm_package_path(version)
    if not isinstance(entry, dict) or entry.get("filename") != expected:
        raise VerificationError("npm_pack_output_invalid", STAGE)
    identities = {"name": PACKAGE_NAME, "version": version, "id": f"{PACKAGE_NAME}@{version}"}
    # Legacy reports may omit identity fields; their exact filename still
    # binds name/version. npm 12's keyed report requires explicit identity.
    if any((field in entry or keyed and field != "id") and entry.get(field) != identity
           for field, identity in identities.items()):
        raise VerificationError("npm_pack_output_invalid", STAGE)
    return expected
