"""Native case selection, scenario-specific controls and continuation eligibility."""

import argparse

from scripts.acceptance.evidence.validation import AcceptanceFailure
from scripts.acceptance.native.errors import BlockedFailure
from scripts.acceptance.native.constants import PROFILES
from scripts.acceptance.native.constants import ProviderProfile
from scripts.acceptance.native.constants import PI_SESSION_MISS_SCENARIO
from scripts.acceptance.native.constants import CANCELLATION_SCENARIOS
from scripts.acceptance.native.constants import GUIDANCE_SCENARIOS
from scripts.acceptance.native.constants import cancellation_budget
from scripts.acceptance.native import dialogue
from scripts.acceptance.native import extensions
from scripts.acceptance.native import hooks
from scripts.acceptance.native.guidance import scenario as guidance
from scripts.acceptance.native import mode_switch
from scripts.acceptance.native import unshown_question


CONTINUATION_COMMANDS = ("dispatch", "continue")
# Providers selected for the workspace-write timeout-resume scenario.
TIMEOUT_RESUME_PROVIDERS = frozenset({"codex:exec", "opencode:run"})


def _scenario(provider: str, mode: str, requested: str | None) -> str:
    """Resolve the case scenario and refuse any provider or permission it does not support."""
    scenario = requested
    if scenario is None:
        scenario = "write" if mode == "workspace-write" else "read-only"
    if scenario not in {"read-only", "write", "permissions", "planning", "cancel-output", "cancel-question",
                        "mcp", "mcp-interactive", "hooks", "hooks-interactive",
                        "timeout-resume", "interactive", "non-git",
                        PI_SESSION_MISS_SCENARIO, unshown_question.SCENARIO, mode_switch.SCENARIO,
                        *GUIDANCE_SCENARIOS, *dialogue.SCENARIOS}:
        raise AcceptanceFailure(f"unsupported native acceptance scenario: {scenario}")
    if mode == "unrestricted" and scenario != mode_switch.SCENARIO:
        raise AcceptanceFailure("unrestricted permission is supported only by the mode-switch scenario")
    if scenario == mode_switch.SCENARIO and not mode_switch.supports(provider, mode):
        raise AcceptanceFailure("mode-switch scenario requires claude:print, ccr:print, codex:exec, opencode:run or "
                                "pi:json in a permission mode that supports interaction")
    if scenario in GUIDANCE_SCENARIOS and not guidance.supports(scenario, provider, mode):
        raise AcceptanceFailure(guidance.requirement(scenario))
    if scenario == "read-only" and mode != "read-only":
        raise AcceptanceFailure("read-only scenario requires --permission read-only")
    if scenario == "write" and mode != "workspace-write":
        raise AcceptanceFailure("write scenario requires --permission workspace-write")
    if scenario == "non-git" and provider != "codex:exec":
        raise AcceptanceFailure("non-git scenario requires codex:exec")
    if scenario == "timeout-resume" and (provider not in TIMEOUT_RESUME_PROVIDERS or
                                         mode != "workspace-write"):
        raise AcceptanceFailure("timeout-resume scenario requires codex:exec or opencode:run workspace-write")
    if scenario == "permissions" and provider not in {"claude:print", "codex:exec"}:
        raise AcceptanceFailure("permissions scenario requires claude:print or codex:exec")
    if scenario == "planning" and (provider not in {"claude:print", "codex:exec"} or mode != "read-only"):
        raise AcceptanceFailure("planning scenario requires claude:print or codex:exec read-only")
    if scenario in CANCELLATION_SCENARIOS:
        required_mode = "workspace-write" if scenario == "cancel-output" else "read-only"
        if provider not in {"claude:print", "codex:exec"} or mode != required_mode:
            raise AcceptanceFailure(f"{scenario} requires claude:print or codex:exec {required_mode}")
    if scenario == "mcp" and provider not in {"claude:print", "codex:exec"}:
        raise AcceptanceFailure("mcp scenario requires claude:print or codex:exec")
    if scenario == "mcp-interactive" and provider != "codex:exec":
        raise AcceptanceFailure("mcp-interactive scenario requires codex:exec")
    if scenario in hooks.SCENARIOS and (provider != "codex:exec" or mode != "workspace-write"):
        raise AcceptanceFailure("hook scenarios require codex:exec workspace-write")
    if scenario == "interactive" and not (provider == "codex:exec" or
                                          (provider == "claude:print" and mode == "read-only")):
        raise AcceptanceFailure("interactive scenario requires codex:exec or claude:print read-only")
    if scenario == PI_SESSION_MISS_SCENARIO and (provider != "pi:json" or mode != "read-only"):
        raise AcceptanceFailure("Pi session-miss scenario requires pi:json read-only")
    if scenario == unshown_question.SCENARIO and (provider != "opencode:run" or mode != "read-only"):
        raise AcceptanceFailure("unshown-question scenario requires opencode:run read-only")
    if scenario in dialogue.SCENARIOS and (provider != "opencode:run" or mode != "workspace-write"):
        raise AcceptanceFailure(f"{scenario} scenario requires opencode:run workspace-write")
    return scenario


def _continuation_command(provider: str, scenario: str, requested: str | None) -> str:
    """Resolve the successor's public command; only plain resumable cases may select one."""
    if scenario == PI_SESSION_MISS_SCENARIO:
        if requested not in (None, "continue"):
            raise AcceptanceFailure("Pi session-miss scenario continues through public continue")
        return "continue"
    if requested is None or requested == "dispatch":
        return "dispatch"
    if (requested not in CONTINUATION_COMMANDS or scenario not in {"read-only", "write"} or
            provider == "codex:review"):
        raise AcceptanceFailure("--continuation-command continue requires a read-only or write resumable case")
    return requested


def resolve(args: argparse.Namespace) -> tuple[ProviderProfile, str, str, str, bool]:
    """Select a supported native case before resolving any installed executables."""
    if args.provider not in PROFILES:
        raise AcceptanceFailure(f"unsupported live provider: {args.provider}")
    profile = PROFILES[args.provider]
    requested_mode = args.mode or profile["default_mode"]
    if requested_mode not in profile["modes"]:
        supported = ", ".join(profile["modes"])
        raise AcceptanceFailure(f"{args.provider} does not support {requested_mode}; supports {supported}")
    scenario = _scenario(args.provider, requested_mode, getattr(args, "scenario", None))
    cancel_budget = getattr(args, "cancel_budget", None)
    if scenario in CANCELLATION_SCENARIOS:
        try:
            cancellation_budget(cancel_budget)
        except ValueError as error:
            raise AcceptanceFailure(str(error)) from error
    elif cancel_budget is not None:
        raise AcceptanceFailure("--cancel-budget requires a cancellation scenario")
    if scenario not in extensions.MCP_SCENARIOS and (
            getattr(args, "mcp_era", None) is not None or getattr(args, "mcp_behavior", None) is not None):
        raise AcceptanceFailure("--mcp-era and --mcp-behavior require an MCP scenario")
    if (args.provider == "codex:exec" and scenario == "mcp" and
            getattr(args, "mcp_behavior", None) == "initialize-failure"):
        raise BlockedFailure("Codex exec JSONL omits root MCP startup status; use mcp-interactive "
                             "for a structured initialization-failure check")
    if scenario in hooks.SCENARIOS:
        hooks.selection(args)
        if scenario == "hooks":
            raise BlockedFailure("Codex exec JSONL omits hook lifecycle; use hooks-interactive for "
                                 "structured native hook proof")
    elif any(getattr(args, name, None) is not None for name in (
            "hook_kind", "hook_phase", "hook_result", "hook_control")):
        raise AcceptanceFailure("--hook options require a hook scenario")
    continuation_command = _continuation_command(args.provider, scenario,
                                                 getattr(args, "continuation_command", None))
    discover_models = bool(getattr(args, "discover_models", False))
    extensions.preparation_wait(args, args.provider, scenario, discovery_only=discover_models)
    return profile, requested_mode, scenario, continuation_command, discover_models
