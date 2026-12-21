"""Require a supported fresh host with no installed formula or tap."""

from __future__ import annotations

from scripts.acceptance.evidence.source import VerificationError
from scripts.release_verification.published.prefixes import HOMEBREW_FORMULA
from scripts.release_verification.published.prefixes import homebrew_prefixes


def _lines(raw: bytes, code: str) -> list[str]:
    try:
        return raw.decode("utf-8").splitlines()
    except UnicodeError:
        raise VerificationError(code, "homebrew-observe") from None


def require_fresh(run, brew: str, tap: str, *, host_os: str) -> str:
    """Return the prefix supported on ``host_os``; refuse a Homebrew that already has the tap or formula."""
    prefix = _lines(run("homebrew-prefix", [brew, "--prefix"], capture=True, timeout=30),
                    "homebrew_prefix_invalid")
    if len(prefix) != 1 or prefix[0] not in homebrew_prefixes(host_os):
        raise VerificationError("homebrew_prefix_unsupported", "homebrew-observe")
    taps = _lines(run("homebrew-taps", [brew, "tap"], capture=True, timeout=30), "homebrew_tap_list_invalid")
    installed = _lines(run("homebrew-installed", [brew, "list", "--formula", "-1"], capture=True, timeout=60),
                       "homebrew_list_invalid")
    if tap in taps or {HOMEBREW_FORMULA, f"{tap}/{HOMEBREW_FORMULA}"} & set(installed):
        raise VerificationError("homebrew_not_fresh", "homebrew-observe")
    return prefix[0]
