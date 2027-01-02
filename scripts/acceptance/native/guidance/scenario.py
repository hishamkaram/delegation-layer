"""Choose the guidance control for a provider's native protocol."""

from __future__ import annotations

from scripts.acceptance.native.constants import GUIDANCE_AGENT_SCENARIO, GUIDANCE_SCENARIO
from scripts.acceptance.native.guidance import antigravity, claude, codex, moments, pi

# These guide one task at each moment of a turn.
CONTROLS = {"antigravity:print": antigravity.CONTROL, "codex:exec": codex.CONTROL, "pi:json": pi.CONTROL}
# These guide one task at every moment and prove that a live attach shows it.
CLAUDE_PERMISSIONS = {"claude:print": ("workspace-write",), "ccr:print": ("workspace-write",)}
# The permission modes in which each provider runs a scenario.
PERMISSIONS = {
    GUIDANCE_SCENARIO: {**{provider: (control.permission,) for provider, control in CONTROLS.items()},
                        **CLAUDE_PERMISSIONS, "claude:print": ("read-only", "workspace-write")},
    GUIDANCE_AGENT_SCENARIO: CLAUDE_PERMISSIONS,
}


def supports(scenario: str, provider: str, permission: str) -> bool:
    return permission in PERMISSIONS[scenario].get(provider, ())


def requirement(scenario: str) -> str:
    """Name every provider and permission mode that runs the scenario."""
    cases = " or ".join(f"{provider} with {' or '.join(modes)}" for provider, modes in PERMISSIONS[scenario].items())
    return f"{scenario} scenario requires {cases}"


def run(owner) -> int:
    if control := CONTROLS.get(owner.provider):
        return moments.run(owner, control)
    return claude.run(owner)
