"""Arguments for invoking the exact local npm package."""

from __future__ import annotations

from pathlib import Path

from scripts.release_verification.published.registry import NPM_PACKAGE


def package_command_args(package: Path, extra: list[str]) -> list[str]:
    """npm exec arguments for the exact local package; extra are the package CLI arguments."""
    return ["exec", "--yes", f"--package={package}", "--", NPM_PACKAGE, *extra]
