"""Validate the advertised and installed Homebrew version and tap."""

from __future__ import annotations

from scripts.acceptance.evidence.source import VerificationError
from scripts.release_verification.published.prefixes import HOMEBREW_FORMULA


def installed_layout(info: dict, version: str, tap: str) -> dict[str, str]:
    """The ``brew info --json=v2`` facts of exactly one installed version from ``tap``."""
    try:
        formula = info["formulae"][0]
        stable = formula["versions"]["stable"]
        installed = [item["version"] for item in formula["installed"]]
    except (KeyError, IndexError, TypeError):
        raise VerificationError("homebrew_info_invalid", "homebrew-info") from None
    if (formula.get("name") != HOMEBREW_FORMULA or formula.get("tap") != tap
            or stable != version or installed != [version]):
        raise VerificationError("homebrew_version_mismatch", "homebrew-info")
    return {"version": version, "tap": tap}
