"""Verified published installation facts and partial evidence ledger."""

from __future__ import annotations

from dataclasses import dataclass

from scripts.release_verification.installation import InstalledExecutables
from scripts.release_verification.published.registry import PackageIdentity


@dataclass(frozen=True)
class InstallFacts:
    label: str
    requested: str
    binaries: InstalledExecutables
    skill_files: int


@dataclass(frozen=True)
class NpmFacts:
    identity: PackageIdentity
    skill_commit: str
    default_pass: str
    installs: tuple[InstallFacts, ...]


def record_fact(receipt: dict, key: str, value: object) -> None:
    """Publish one verified fact into the receipt's partial-publication ledger."""
    receipt["published"]["verified"][key] = value
