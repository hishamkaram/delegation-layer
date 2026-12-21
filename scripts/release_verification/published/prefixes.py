"""Homebrew formula name and supported installation prefixes."""

from __future__ import annotations


HOMEBREW_FORMULA = "delegation-layer"


# The supported Homebrew prefixes of each host OS; no other OS has one.
_HOMEBREW_PREFIXES = (
    ("Darwin", ("/opt/homebrew", "/usr/local")),
    ("Linux", ("/home/linuxbrew/.linuxbrew",)),
)


def homebrew_prefixes(os_name: str) -> tuple[str, ...]:
    """The supported Homebrew prefixes of the host OS ``os_name``; empty when it has none."""
    return dict(_HOMEBREW_PREFIXES).get(os_name, ())
