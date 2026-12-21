"""Observe registry versions, latest tag and exact package identity."""

from __future__ import annotations

import json

from scripts.release_verification.candidate.observations import CandidateArtifact
from scripts.release_verification.publication.contract import Absent
from scripts.release_verification.publication.package import NpmPackage
from scripts.acceptance.evidence.source import VerificationError
from scripts.release_verification.published.registry import NPM_PACKAGE
from scripts.release_verification.published.registry import NPM_REGISTRY
from scripts.release_verification.published.registry import PackageIdentity
from scripts.release_verification.published.registry import parse_npm_latest
from scripts.release_verification.published.registry import parse_npm_view
from scripts.release_verification.ports import ConsumerPorts


STAGE = "deliver-candidate-npm"


READ_TIMEOUT = 60


_VIEW_FIELDS = ("name", "version", "dist.integrity", "dist.shasum", "dist.tarball", "gitHead")


class _Npm:
    """The one npm executable, trusted environment and working directory of this delivery."""

    def __init__(self, ports: ConsumerPorts, receipt: dict, environment: dict[str, str],
                 artifact: CandidateArtifact):
        if not all(isinstance(key, str) and isinstance(value, str) for key, value in environment.items()):
            raise VerificationError("candidate_npm_environment_invalid", STAGE)
        npm = ports.which("npm")
        if npm is None:
            raise VerificationError("npm_unavailable", "locate-tools")
        self.ports, self.receipt, self.environment, self.npm = ports, receipt, environment, npm
        # The payload holds only the manifest's files, so no project npm configuration applies.
        self.cwd = artifact.payload

    def run(self, name: str, args: list[str], *, capture: bool = False, timeout: int = READ_TIMEOUT) -> bytes:
        return self.ports.run(self.receipt, name, [self.npm, *args, "--registry", NPM_REGISTRY],
                              self.environment, capture=capture, timeout=timeout, cwd=self.cwd)


def _observe(npm: _Npm, prefix: str, expected: NpmPackage, release_commit: str) -> PackageIdentity | Absent:
    """Absence only from the complete listing; a listed version must have exact metadata."""
    versions = _versions(npm.run(f"{prefix}-versions", ["view", NPM_PACKAGE, "versions", "--json"],
                                 capture=True))
    if expected.version not in versions:
        return Absent.ABSENT
    raw = npm.run(f"{prefix}-metadata", ["view", f"{NPM_PACKAGE}@{expected.version}", *_VIEW_FIELDS, "--json"],
                  capture=True)
    return parse_npm_view(raw, expected.version, release_commit)


def _latest(npm: _Npm, name: str) -> str:
    return parse_npm_latest(npm.run(name, ["view", NPM_PACKAGE, "dist-tags.latest", "--json"], capture=True))


def _versions(raw: bytes) -> frozenset[str]:
    """The registry's complete version list; any other shape is unknown, never empty."""
    try:
        value = json.loads(raw)
    except (UnicodeError, json.JSONDecodeError, RecursionError):
        raise VerificationError("candidate_npm_versions_invalid", STAGE) from None
    if (not isinstance(value, list) or not value
            or not all(isinstance(item, str) and item for item in value) or len(set(value)) != len(value)):
        raise VerificationError("candidate_npm_versions_invalid", STAGE)
    return frozenset(value)
