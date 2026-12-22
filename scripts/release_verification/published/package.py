"""Bounded inspection of packed npm manifests and skill contents."""

from __future__ import annotations

from dataclasses import dataclass
from pathlib import Path
import hashlib
import io
import json
import tarfile

from scripts.acceptance.evidence.source import MAX_OUTPUT
from scripts.acceptance.evidence.source import MAX_SOURCE_FILE
from scripts.acceptance.evidence.source import VerificationError
from scripts.acceptance.evidence.source import _bounded_file_bytes
from scripts.release_verification.published.destinations import EvidenceDestinations
from scripts.release_verification.published.destinations import CHECKSUMS, LAUNCHER, WRAPPER
from scripts.release_verification.published.destinations import MANIFEST
from scripts.release_verification.published.destinations import SKILL_ROOT
from scripts.release_verification.published.registry import MAX_PACKAGE
from scripts.release_verification.published.skill import MAX_SKILL_FILES


_MAX_PACKAGE_MEMBERS = 2048


_MAX_PACKAGE_EXPANDED = 64 * 1024 * 1024


@dataclass(frozen=True)
class PackageContents:
    manifest: dict
    skill_digests: dict[str, str]
    checksums: bytes | None
    launchers: frozenset[str]


def read_package_bytes(tarball: Path) -> bytes:
    return _bounded_file_bytes(tarball, MAX_PACKAGE, "npm_pack_too_large")


def read_package(data: bytes) -> PackageContents:
    """Read package identity and release inputs without extracting to disk."""
    manifest: dict | None = None
    checksums = None
    launchers = set()
    digests: dict[str, str] = {}
    destinations = EvidenceDestinations()
    expanded = 0
    try:
        with tarfile.open(fileobj=io.BytesIO(data), mode="r:gz") as bundle:
            for count, member in enumerate(bundle, 1):
                expanded += max(member.size, 0)
                if (count > _MAX_PACKAGE_MEMBERS or expanded > _MAX_PACKAGE_EXPANDED
                        or member.name.startswith("/") or "\\" in member.name
                        or ".." in member.name.split("/")):
                    raise VerificationError("npm_pack_member_invalid", "npm-pack")
                destination = destinations.claim(member.name, directory=member.isdir())
                if destination == MANIFEST:
                    manifest = _package_manifest(bundle, member)
                elif destination == CHECKSUMS:
                    checksums = _metadata(bundle, member)
                elif destination in (LAUNCHER, WRAPPER):
                    if not member.isfile() or not member.size or not member.mode & 0o100:
                        raise VerificationError("npm_pack_member_invalid", "npm-pack")
                    launchers.add(destination.as_posix())
                elif destination is not None:
                    relative = destination.relative_to(SKILL_ROOT).as_posix()
                    digests[relative] = _member_digest(bundle, member)
                    if len(digests) > MAX_SKILL_FILES:
                        raise VerificationError("npm_pack_member_invalid", "npm-pack")
    except (OSError, tarfile.TarError, EOFError):
        raise VerificationError("npm_pack_archive_invalid", "npm-pack") from None
    if manifest is None:
        raise VerificationError("npm_pack_manifest_missing", "npm-pack")
    return PackageContents(manifest, digests, checksums, frozenset(launchers))


def _member_digest(bundle: tarfile.TarFile, member: tarfile.TarInfo) -> str:
    source = bundle.extractfile(member) if member.isfile() else None
    if source is None or member.size > MAX_SOURCE_FILE:
        raise VerificationError("npm_pack_member_invalid", "npm-pack")
    with source:
        return hashlib.sha256(source.read(MAX_SOURCE_FILE + 1)).hexdigest()


def _metadata(bundle: tarfile.TarFile, member: tarfile.TarInfo) -> bytes:
    source = bundle.extractfile(member) if member.isfile() else None
    if source is None or member.size > MAX_OUTPUT:
        raise VerificationError("npm_pack_member_invalid", "npm-pack")
    with source:
        return source.read(MAX_OUTPUT + 1)


def _package_manifest(bundle: tarfile.TarFile, member: tarfile.TarInfo) -> dict:
    try:
        value = json.loads(_metadata(bundle, member))
    except (UnicodeError, json.JSONDecodeError, RecursionError):
        raise VerificationError("npm_pack_manifest_invalid", "npm-pack") from None
    if not isinstance(value, dict):
        raise VerificationError("npm_pack_manifest_invalid", "npm-pack")
    return value
