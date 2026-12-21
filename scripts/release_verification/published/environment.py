"""Allowlisted child environments for package consumers."""

from __future__ import annotations

from collections.abc import Mapping

from scripts.release_verification.published import registry


_TLS_PASSTHROUGH = ("SSL_CERT_FILE", "SSL_CERT_DIR", "NODE_EXTRA_CA_CERTS")


def _passthrough(inherited: Mapping[str, str]) -> dict[str, str]:
    return {name: inherited[name] for name in _TLS_PASSTHROUGH if inherited.get(name)}


def npm_environment(
        *, path: str, home: str, cache: str, user_npmrc: str, global_npmrc: str,
        inherited: Mapping[str, str]) -> dict[str, str]:
    """Allowlisted npm child environment: private config, explicit registry, no tokens."""
    return {
        "PATH": path, "HOME": home, "TMPDIR": home, "LANG": "C", "LC_ALL": "C",
        "npm_config_cache": cache, "npm_config_userconfig": user_npmrc,
        "npm_config_globalconfig": global_npmrc, "npm_config_registry": registry.NPM_REGISTRY,
        "npm_config_update_notifier": "false", "npm_config_fund": "false",
        "npm_config_audit": "false", "npm_config_loglevel": "error",
        **_passthrough(inherited),
    }


def homebrew_environment(*, path: str, home: str, inherited: Mapping[str, str]) -> dict[str, str]:
    return {
        "PATH": path, "HOME": home, "TMPDIR": home, "LANG": "C", "LC_ALL": "C",
        "HOMEBREW_NO_ANALYTICS": "1", "HOMEBREW_NO_AUTO_UPDATE": "1",
        "HOMEBREW_NO_ENV_HINTS": "1", "HOMEBREW_NO_INSTALL_CLEANUP": "1",
        "NONINTERACTIVE": "1", **_passthrough(inherited),
    }
