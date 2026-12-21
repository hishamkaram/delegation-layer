"""Require a supported Homebrew host and command inventory."""

from __future__ import annotations

from scripts.acceptance.evidence.source import VerificationError
from scripts.release_verification.published.prefixes import homebrew_prefixes


STAGE = "candidate-install-brew"


def require_brew_host(os_name: str) -> None:
    """Refuse, before any child, a host OS that has no supported Homebrew prefix."""
    if not homebrew_prefixes(os_name):
        raise VerificationError("homebrew_host_unsupported", "homebrew-observe")


def _brew_commands(reply: bytes) -> frozenset[str]:
    """Brew's public command names; the proof needs at least ``install`` and ``tap-new``."""
    try:
        names = frozenset(reply.decode("utf-8").split())
    except UnicodeDecodeError:
        raise VerificationError("homebrew_commands_invalid", STAGE) from None
    if not {"install", "tap-new"} <= names:
        raise VerificationError("homebrew_commands_invalid", STAGE)
    return names
