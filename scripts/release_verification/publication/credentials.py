"""Construct isolated publication credentials for each destination."""

from __future__ import annotations

from collections.abc import Mapping
from dataclasses import dataclass
from pathlib import Path

from scripts.acceptance.evidence.source import child_environment
from scripts.acceptance.evidence.source import VerificationError
from scripts.release_verification.published.registry import NPM_REGISTRY


NPM_USER_CONFIG = f"//{NPM_REGISTRY.removeprefix('https://')}:_authToken=${{NPM_TOKEN}}\n".encode()


@dataclass(frozen=True)
class _Environments:
    github: dict[str, str]
    tap: dict[str, str]
    npm: dict[str, str]
    npm_user_config: bytes


def _environments(environment: Mapping[str, str], npm_config: Path, *, resume_published: bool) -> _Environments:
    names = ("GH_TOKEN", "HOMEBREW_TAP_TOKEN", *(() if resume_published else ("NPM_TOKEN",)))
    missing = [name for name in names if not environment.get(name)]
    if missing:
        raise VerificationError("publication_credentials_missing:" + ",".join(name.lower() for name in missing),
                                "credentials")
    base = child_environment(environment)
    token = {} if resume_published else {"NPM_TOKEN": environment["NPM_TOKEN"]}
    return _Environments(
        github={**base, "GH_TOKEN": environment["GH_TOKEN"], "GH_PROMPT_DISABLED": "1"},
        tap={**base, "GH_TOKEN": environment["HOMEBREW_TAP_TOKEN"], "GH_PROMPT_DISABLED": "1"},
        npm={**base, **token, "NPM_CONFIG_USERCONFIG": str(npm_config / "user.npmrc"),
             "NPM_CONFIG_GLOBALCONFIG": str(npm_config / "global.npmrc")},
        npm_user_config=b"" if resume_published else NPM_USER_CONFIG)
