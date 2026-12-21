"""Require separate source, work, payload and receipt paths before admission."""

from __future__ import annotations

from dataclasses import dataclass
from pathlib import Path

from scripts.release_verification.candidate_build.plan import STAGE
from scripts.acceptance.evidence.source import VerificationError


@dataclass(frozen=True)
class BuildPaths:
    source_root: Path
    work_dir: Path
    output_dir: Path
    receipt_path: Path
    goreleaser: Path
    python: str


def _require_disjoint_paths(paths: BuildPaths) -> None:
    """Refuse aliasing before any effect: the receipt and both trees stay disjoint, outside the source."""
    source = paths.source_root.resolve()
    work, output, receipt = (target.resolve() for target in (
        paths.work_dir, paths.output_dir, paths.receipt_path))
    if any(source == target or source in target.parents for target in (work, output, receipt)):
        raise VerificationError("build_path_inside_source", STAGE)
    if work == output or work in output.parents or output in work.parents:
        raise VerificationError("build_paths_overlap", STAGE)
    if any(tree == receipt or tree in receipt.parents for tree in (work, output)):
        raise VerificationError("build_receipt_inside_owned_tree", STAGE)
