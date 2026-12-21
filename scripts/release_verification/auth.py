"""Choose explicit GitHub CLI credentials without exposing local tokens."""

from __future__ import annotations

import os

from scripts.acceptance.evidence.source import VerificationError


GITHUB_AUTH_MODES = ("environment", "local-config")


def gh_environment(*, auth_mode: str = "environment") -> dict[str, str]:
    """Return the gh child environment; local-config never reads or forwards a token."""
    env = os.environ.copy()
    if auth_mode == "environment":
        token = env.get("GH_TOKEN") or env.get("GITHUB_TOKEN")
        if not token:
            raise VerificationError("github_auth_unavailable", "github-auth")
        env.update({"GH_TOKEN": token, "GH_PROMPT_DISABLED": "1"})
        return env
    if auth_mode != "local-config":
        raise VerificationError("github_auth_mode_invalid", "github-auth")
    for name in ("GH_TOKEN", "GITHUB_TOKEN", "GH_ENTERPRISE_TOKEN", "GITHUB_ENTERPRISE_TOKEN"):
        env.pop(name, None)
    env["GH_PROMPT_DISABLED"] = "1"
    return env
