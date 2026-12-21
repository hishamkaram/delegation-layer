"""Owned build paths and command environment for one candidate."""

from __future__ import annotations

from collections.abc import Mapping
from dataclasses import dataclass
from pathlib import Path

from scripts.acceptance.directories.operations import DirectoryOwner
from scripts.release_verification.candidate_build.plan import BuildRequest
from scripts.acceptance.evidence.source import command


@dataclass(frozen=True)
class BuildContext:
    """Paths, owner and environment shared by the build steps of one candidate."""

    request: BuildRequest
    receipt: dict
    environment: Mapping[str, str]
    clone: Path
    work: Path
    output: Path
    owner: DirectoryOwner
    goreleaser: Path


def run(context: BuildContext, name: str, argv: list[str], *, cwd: Path, timeout: float,
        capture: bool = False) -> bytes:
    return command(context.receipt, name, argv, dict(context.environment), capture=capture,
                   timeout=timeout, cwd=cwd)
