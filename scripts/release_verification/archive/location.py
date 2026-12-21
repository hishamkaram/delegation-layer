"""Validate exact archive, extraction and receipt locations."""

from __future__ import annotations

from pathlib import Path
import os

from scripts.acceptance.evidence.source import VerificationError
from scripts.acceptance.evidence.source import _reject_parent_components
from scripts.acceptance.evidence.source import _reject_symlink_components


def release_paths(args, receipt_path: Path) -> tuple[Path, Path, Path]:
    value = os.environ.get("RUNNER_TEMP")
    if not value:
        raise VerificationError("runner_temp_unavailable", "validate-paths")
    runner_value = Path(value)
    _reject_parent_components(runner_value, "unsafe_release_paths")
    _reject_symlink_components(runner_value, "unsafe_release_paths")
    _reject_parent_components(Path(args.assets_dir), "unsafe_release_paths")
    _reject_symlink_components(Path(args.assets_dir), "unsafe_release_paths")
    _reject_parent_components(Path(args.extract_dir), "unsafe_release_paths")
    _reject_symlink_components(Path(args.extract_dir), "unsafe_release_paths")
    _reject_parent_components(receipt_path, "unsafe_release_paths")
    _reject_symlink_components(receipt_path, "unsafe_release_paths")
    runner = runner_value.resolve()
    assets, extracted = runner / "delegation-layer-release", runner / "delegation-layer-release" / "extracted"
    if Path(args.assets_dir).resolve() != assets or Path(args.extract_dir).resolve() != extracted:
        raise VerificationError("unsafe_release_paths", "validate-paths")
    if assets.is_symlink() or extracted.is_symlink():
        raise VerificationError("unsafe_release_paths", "validate-paths")
    try:
        receipt_path.resolve().relative_to(assets)
    except ValueError:
        return runner, assets, extracted
    raise VerificationError("receipt_inside_cleanup_scope", "validate-paths")
