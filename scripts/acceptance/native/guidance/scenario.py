"""Choose the guidance control for a provider's native protocol."""

from __future__ import annotations

from scripts.acceptance.native.constants import GUIDANCE_SCENARIO
from scripts.acceptance.native.guidance import claude, codex

CODEX_PROVIDER = "codex:exec"
CLAUDE_PROVIDERS = frozenset({"claude:print", "ccr:print"})


def supports(scenario: str, provider: str, permission: str) -> bool:
    if provider == CODEX_PROVIDER:
        return scenario == GUIDANCE_SCENARIO and permission == "read-only"
    return provider in CLAUDE_PROVIDERS and permission == "workspace-write"


def run(owner) -> int:
    return codex.run(owner) if owner.provider == CODEX_PROVIDER else claude.run(owner)
