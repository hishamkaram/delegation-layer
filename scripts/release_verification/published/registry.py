"""Published package identity, registry records and exact archive bytes."""

from __future__ import annotations

from dataclasses import dataclass
import base64
import hashlib
import json
import re

from scripts.acceptance.evidence.source import VerificationError


NPM_PACKAGE = "delegation-layer"


NPM_REGISTRY = "https://registry.npmjs.org/"


MAX_PACKAGE = 16 * 1024 * 1024


INTEGRITY_RE = re.compile(r"^sha512-[A-Za-z0-9+/]{86}==$")


SHASUM_RE = re.compile(r"^[0-9a-f]{40}$")


@dataclass(frozen=True)
class PackageIdentity:
    name: str
    version: str
    integrity: str
    shasum: str
    tarball: str
    git_head: str | None


def npm_integrity(data: bytes) -> str:
    return "sha512-" + base64.b64encode(hashlib.sha512(data).digest()).decode("ascii")


def npm_shasum(data: bytes) -> str:
    return hashlib.sha1(data, usedforsecurity=False).hexdigest()


def _json_value(raw: bytes, code: str, stage: str) -> object:
    try:
        return json.loads(raw)
    except (UnicodeError, json.JSONDecodeError, RecursionError):
        raise VerificationError(code, stage) from None


def _single_object(document: object) -> object:
    """npm renders one exact match as an object or a one-element list, and pack keys it by name."""
    if isinstance(document, list) and len(document) == 1:
        return document[0]
    if isinstance(document, dict) and len(document) == 1:
        (value,) = document.values()
        if isinstance(value, dict):
            return value
    return document


def _field(document: dict, dotted: str) -> object:
    if dotted in document:
        return document[dotted]
    current: object = document
    for part in dotted.split("."):
        if not isinstance(current, dict) or part not in current:
            return None
        current = current[part]
    return current


def registry_tarball_url(version: str) -> str:
    return f"{NPM_REGISTRY}{NPM_PACKAGE}/-/{NPM_PACKAGE}-{version}.tgz"


def parse_npm_view(raw: bytes, package_version: str, release_commit: str) -> PackageIdentity:
    document = _single_object(_json_value(raw, "npm_view_invalid", "npm-view"))
    if not isinstance(document, dict):
        raise VerificationError("npm_view_invalid", "npm-view")
    values = {key: _field(document, key) for key in (
        "name", "version", "dist.integrity", "dist.shasum", "dist.tarball")}
    head = _field(document, "gitHead")
    if (values["name"] != NPM_PACKAGE or values["version"] != package_version
            or not isinstance(values["dist.integrity"], str)
            or not INTEGRITY_RE.fullmatch(values["dist.integrity"])
            or not isinstance(values["dist.shasum"], str)
            or not SHASUM_RE.fullmatch(values["dist.shasum"])
            or values["dist.tarball"] != registry_tarball_url(package_version)):
        raise VerificationError("npm_package_identity_mismatch", "npm-view")
    if head is not None and (not isinstance(head, str) or head != release_commit):
        raise VerificationError("npm_package_revision_mismatch", "npm-view")
    return PackageIdentity(
        name=NPM_PACKAGE, version=package_version, integrity=values["dist.integrity"],
        shasum=values["dist.shasum"], tarball=registry_tarball_url(package_version), git_head=head,
    )


def parse_npm_latest(raw: bytes) -> str:
    value = _json_value(raw, "npm_latest_invalid", "npm-latest")
    if isinstance(value, list) and len(value) == 1:
        value = value[0]
    if not isinstance(value, str) or not re.fullmatch(r"[0-9]+\.[0-9]+\.[0-9]+", value):
        raise VerificationError("npm_latest_invalid", "npm-latest")
    return value


def parse_pack_filename(raw: bytes, identity: PackageIdentity) -> str:
    entry = _single_object(_json_value(raw, "npm_pack_invalid", "npm-pack"))
    if (not isinstance(entry, dict) or entry.get("name") != identity.name
            or entry.get("version") != identity.version
            or entry.get("integrity") != identity.integrity
            or entry.get("shasum") != identity.shasum):
        raise VerificationError("npm_pack_identity_mismatch", "npm-pack")
    filename = entry.get("filename")
    if (not isinstance(filename, str) or "/" in filename or "\\" in filename
            or not filename.endswith(".tgz") or filename.startswith(".")):
        raise VerificationError("npm_pack_identity_mismatch", "npm-pack")
    return filename


def check_package_bytes(data: bytes, identity: PackageIdentity) -> None:
    if (npm_integrity(data) != identity.integrity or npm_shasum(data) != identity.shasum):
        raise VerificationError("npm_pack_integrity_mismatch", "npm-pack")
