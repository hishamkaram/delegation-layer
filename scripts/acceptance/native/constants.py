"""Immutable native acceptance budgets, profiles, and validation limits."""

from dataclasses import dataclass
from typing import NotRequired, TypedDict


class ProviderProfile(TypedDict):
    executable: str
    modes: tuple[str, ...]
    default_mode: str
    authentication_status: NotRequired[tuple[str, ...]]


PROFILES: dict[str, ProviderProfile] = {
    "ccr:print": {
        "executable": "ccr", "modes": ("read-only", "workspace-write"),
        "default_mode": "read-only",
    },
    "antigravity:print": {
        "executable": "agy", "modes": ("read-only", "workspace-write"),
        "default_mode": "workspace-write",
    },
    "claude:print": {
        "executable": "claude", "modes": ("read-only", "workspace-write"),
        "default_mode": "read-only",
        "authentication_status": ("auth", "status"),
    },
    "codex:exec": {
        "executable": "codex", "modes": ("read-only", "workspace-write", "unrestricted"),
        "default_mode": "read-only",
    },
    "codex:review": {
        "executable": "codex", "modes": ("read-only",),
        "default_mode": "read-only",
    },
    "opencode:run": {
        "executable": "opencode", "modes": ("read-only", "workspace-write"),
        "default_mode": "read-only",
    },
    "pi:json": {
        "executable": "pi", "modes": ("read-only", "workspace-write"),
        "default_mode": "read-only",
    },
}
# A live provider may need to establish a remote session before it can perform
# the bounded fixture. Keep the gate finite, while giving that first turn the
# same ceiling already used by the model-discovery acceptance path.
TASK_BUDGET = "5m"
CANONICAL_TASK_BUDGET = "5m0s"
TASK_BUDGET_NANOS = 300_000_000_000
WATCH_SECONDS = 330


@dataclass(frozen=True)
class CaseTaskBudget:
    """One case's dispatch budget, its persisted record, and the outer runner wait.

    ``requested`` is the explicit public ``--budget`` argument chosen by the case.
    """

    requested: str
    canonical: str
    nanos: int
    watch_seconds: int


ORDINARY_TASK_BUDGET = CaseTaskBudget(TASK_BUDGET, CANONICAL_TASK_BUDGET, TASK_BUDGET_NANOS, WATCH_SECONDS)
# The review fixture explicitly chooses one hour; this is no product default.
# Its outer wait keeps the ordinary 30-second bootstrap margin.
CODEX_REVIEW_TASK_BUDGET = CaseTaskBudget("1h", "1h0m0s", 3_600_000_000_000, 3_630)
_PROVIDER_TASK_BUDGETS = {"codex:review": CODEX_REVIEW_TASK_BUDGET}


def case_task_budget(provider: str) -> CaseTaskBudget:
    """Return the one budget contract every fresh task of a provider's case uses."""
    return _PROVIDER_TASK_BUDGETS.get(provider, ORDINARY_TASK_BUDGET)


CANCELLATION_SCENARIOS = frozenset({"cancel-output", "cancel-question"})
GUIDANCE_SCENARIO = "guidance"
GUIDANCE_AGENT_SCENARIO = "guidance-agent"
GUIDANCE_SCENARIOS = frozenset({GUIDANCE_SCENARIO, GUIDANCE_AGENT_SCENARIO})
# Scenarios whose every task must request and persist interactive mode.
INTERACTIVE_SCENARIOS = GUIDANCE_SCENARIOS | {
    "interactive", "cancel-question", "mcp-interactive", "hooks-interactive",
    "guided-tool", "guided-answer", "answered-question", "declined-question", "unanswered-question"}
# New tasks of these providers are interactive unless the caller says otherwise.
DEFAULT_INTERACTIVE_PROVIDERS = frozenset({"claude:print"})
CANCELLATION_GATE = "acceptance-native-cancellation"
# Zero is only the derived unlimited projection; the canonical text is the authority.
UNLIMITED_CANCEL_BUDGET = CaseTaskBudget("unlimited", "unlimited", 0, WATCH_SECONDS)


def cancellation_budget(choice: str | None) -> CaseTaskBudget:
    if choice == "finite":
        return ORDINARY_TASK_BUDGET
    if choice == "unlimited":
        return UNLIMITED_CANCEL_BUDGET
    raise ValueError("cancellation scenarios require explicit --cancel-budget finite or unlimited")

# Every native runner-status call is a retained private process capture.
# Poll slowly so a full WATCH_SECONDS wait stays a small, bounded inventory.
RUNNER_STATUS_POLL_SECONDS = 5
TIMEOUT_RESUME_SOURCE_BUDGET = "3m"
CANONICAL_TIMEOUT_RESUME_SOURCE_BUDGET = "3m0s"
TIMEOUT_RESUME_SOURCE_BUDGET_NANOS = 180_000_000_000
TIMEOUT_SOURCE_RUNNER_RESULTS = frozenset({"Success", "Failed"})
# The Pi control proves a continuation under an empty session directory is
# refused. Its receipt names a gate outside the positive "acceptance-native" matrix.
PI_SESSION_MISS_SCENARIO = "pi-session-miss"
PI_SESSION_MISS_GATE = "acceptance-native-pi-session-miss"
# Codex's Linux workspace-write sandbox temporarily materializes these missing
# protected metadata paths. Own them in the isolated timeout fixture so a
# forced provider stop cannot turn interrupted sandbox cleanup into test data.
CODEX_TIMEOUT_BASELINE_DIRECTORIES = (".agents", ".aws", ".codex")
TIMEOUT_LEASE_SETUP_SECONDS = WATCH_SECONDS
TIMEOUT_LEASE_STATUS_INTERVAL_SECONDS = 5
TIMEOUT_LEASE_OBSERVATION_SECONDS = 30
TIMEOUT_LEASE_MAX_BYTES = 512
TIMEOUT_LEASE_MODE = 0o600
# model-discovery-v1 allows provider CLIs to populate a remote model/cache
# catalog on their first run; this outer wait adds supervisor bootstrap time.
MODEL_DISCOVERY_TASK_BUDGET = "5m0s"
MODEL_DISCOVERY_TASK_BUDGET_NANOS = 300_000_000_000
MODEL_DISCOVERY_TIMEOUT_SECONDS = 330
# `delegate models` takes no --budget; Go fixes its one inspection at 5m
# (ModelDiscoveryTimeout) and persists it as the request budget. Receipts keep
# the gate's 5m label beside that persisted value for every provider.
MODEL_DISCOVERY_OPERATION_BUDGET = CaseTaskBudget(
    TASK_BUDGET, MODEL_DISCOVERY_TASK_BUDGET, MODEL_DISCOVERY_TASK_BUDGET_NANOS,
    MODEL_DISCOVERY_TIMEOUT_SECONDS)
MAX_RAW_BYTES = 8 * 1024 * 1024
MAX_CONTROL_BYTES = 1 << 20
AUTHENTICATION_STATUS_CODES = frozenset({401, 403})
MODEL_DISCOVERY_EXIT_CODES = {
    "available": 0,
    "partial": 0,
    "blocked": 2,
    "unavailable": 2,
    "failed": 1,
}
MODEL_DISCOVERY_REQUIRED_KEYS = {
    "schema_version", "command", "provider", "observed_at", "status",
    "reason_code", "complete", "source", "models", "efforts",
}
# Delegate attaches the typed dispatch-failure projection and its fixed public
# message only to an operational discovery failure (internal/app/models.go).
MODEL_DISCOVERY_OPTIONAL_KEYS = frozenset({"failure", "error"})
MODEL_DISCOVERY_FAILURE_STATUSES = frozenset({"failed", "unavailable", "blocked"})
MODEL_DISCOVERY_FAILURE_REQUIRED_KEYS = frozenset({"code", "stage", "next_action"})
MODEL_DISCOVERY_FAILURE_OPTIONAL_KEYS = frozenset({"reason_code", "recovery_command", "inspection"})
MODEL_DISCOVERY_INSPECTION_REQUIRED_KEYS = frozenset({"class", "deadline_state"})
MODEL_DISCOVERY_INSPECTION_OPTIONAL_KEYS = frozenset({"journal_task_id"})
MODEL_INFO_REQUIRED_KEYS = {"id", "efforts"}
MODEL_INFO_OPTIONAL_KEYS = {"name", "default_effort"}
FAILURE_DIAGNOSTICS_BYTES = 256 * 1024
FAILURE_DIAGNOSTICS_MAX_ENTRIES = 4096
FAILURE_DIAGNOSTICS_MAX_TASKS = 512
FAILURE_DIAGNOSTICS_MAX_OMISSIONS = 64
FAILURE_DIAGNOSTICS_TEXT_BYTES = 256
# Native configuration/session locations, never inline credentials or config.
# Keep the shared fixture environment isolated; only this live gate opts in.
NATIVE_DISCOVERY_ENVIRONMENT = frozenset({
    "CODEX_HOME", "CLAUDE_CONFIG_DIR", "ANTHROPIC_CONFIG_DIR",
    "PI_CODING_AGENT_DIR", "PI_CODING_AGENT_SESSION_DIR",
    "OPENCODE_CONFIG", "OPENCODE_CONFIG_DIR", "OPENCODE_TUI_CONFIG",
    "OPENCODE_PERMISSION", "OPENCODE_AUTO_SHARE",
    "GEMINI_HOME", "GEMINI_CLI_HOME", "ANTIGRAVITY_HOME",
    "ANTIGRAVITY_CONFIG_HOME", "AGY_HOME", "AGY_CONFIG_HOME",
    "XDG_CONFIG_HOME", "XDG_CONFIG_DIRS", "XDG_DATA_HOME", "XDG_DATA_DIRS",
    "XDG_STATE_HOME", "XDG_CACHE_HOME", "XDG_RUNTIME_DIR",
    "DBUS_SESSION_BUS_ADDRESS", "SSH_AUTH_SOCK", "TMP", "TEMP",
    "GOCACHE", "GOMODCACHE", "CARGO_HOME", "RUSTUP_HOME",
    "GRADLE_USER_HOME", "NPM_CONFIG_CACHE", "GOPATH",
})
