"""Choose the guidance control for a provider's native protocol."""

from __future__ import annotations

from scripts.acceptance.native.constants import GUIDANCE_SCENARIO
from scripts.acceptance.native.guidance import claude, codex, moments, pi

# These guide one task at each moment of a turn.
CONTROLS = {"codex:exec": codex.CONTROL, "pi:json": pi.CONTROL}
# These guide one task at every moment and prove that a live attach shows it.
CLAUDE_PROVIDERS = frozenset({"claude:print", "ccr:print"})


def supports(scenario: str, provider: str, permission: str) -> bool:
    if control := CONTROLS.get(provider):
        return scenario == GUIDANCE_SCENARIO and permission == control.permission
    return provider in CLAUDE_PROVIDERS and permission == "workspace-write"


def run(owner) -> int:
    if control := CONTROLS.get(owner.provider):
        return moments.run(owner, control)
    return claude.run(owner)
