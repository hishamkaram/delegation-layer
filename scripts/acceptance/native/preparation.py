"""Bounded operator preparation; readiness permits proof, never supplies it.

The caller owns directories and lifecycle. The operator owns native approval
and any native trust records. This module writes one preparation receipt, reads
readiness and returns an immutable journal baseline. It launches nothing and
never edits a native profile. EOF observations are not canonical OS closure.
"""

from __future__ import annotations

from collections.abc import Callable
from dataclasses import dataclass
from pathlib import Path
import stat
import time

from scripts.acceptance.evidence.bounded_files import BoundedReadError, read_bounded_regular_file
from scripts.acceptance.evidence.files import path_present, write_json
from scripts.acceptance.evidence.validation import AcceptanceFailure
from scripts.acceptance.native.compatibility.fixture import CompatibilityFixture, FixtureError, FixtureEvent
from scripts.acceptance.native.errors import BlockedFailure
from scripts.acceptance.native.workspace import workspace_snapshot


RECEIPT_NAME = "native-preparation.json"
READY_NAME = "native-preparation.ready"
MAX_CONFIGURATION_BYTES = 1024 * 1024
MAX_READY_BYTES = 33  # A 32-hex fixture nonce and one optional terminal LF.
_SCENARIOS = frozenset({"mcp", "mcp-interactive", "hooks", "hooks-interactive"})
_ACTIVITY = frozenset({"probe", "write", "hook", "call", "disconnect"})


class PreparationBlocked(BlockedFailure):
    def __init__(self, message: str, *, retain_sources: bool = False) -> None:
        super().__init__(message)
        self.retain_sources = retain_sources


@dataclass(frozen=True)
class HookPreparation:
    event: str
    matcher: str
    kind: str

    def __post_init__(self) -> None:
        if (self.event not in {"PreToolUse", "PostToolUse"} or
                not isinstance(self.matcher, str) or not 1 <= len(self.matcher) <= 1024 or
                self.kind not in {"command", "mcp"}):
            raise AcceptanceFailure("native preparation hook selection is invalid")


@dataclass(frozen=True)
class PreparationInputs:
    provider: str
    scenario: str
    mode: str
    workspace: Path
    configuration: Path
    output: Path
    fixture: CompatibilityFixture
    codex_home: str | None = None
    hook: HookPreparation | None = None


def validate_wait(value: object) -> int | None:
    if value is None:
        return None
    if type(value) is not int or not 1 <= value <= 900:
        raise AcceptanceFailure("--native-preparation-wait requires integer seconds from 1 through 900")
    return value


def requires_preparation(provider: str, scenario: str, mode: str) -> bool:
    return provider == "codex:exec" and (
        scenario in {"mcp", "hooks", "hooks-interactive"} or
        (scenario == "mcp-interactive" and mode == "read-only")
    )


def _directory(path: Path) -> Path:
    if not stat.S_ISDIR(path.lstat().st_mode):
        raise AcceptanceFailure("native preparation requires an existing nonlink directory")
    return path.resolve(strict=True)


def _profile_identity(value: str | None) -> dict[str, object]:
    if value is None:
        return {"selector": "native-default", "path": None, "identity": None}
    if not isinstance(value, str) or not value or not Path(value).is_absolute():
        raise AcceptanceFailure("inherited CODEX_HOME must identify an absolute existing directory")
    path = Path(value).resolve(strict=True)
    metadata = path.stat()
    if not stat.S_ISDIR(metadata.st_mode):
        raise AcceptanceFailure("inherited CODEX_HOME does not identify a directory")
    return {"selector": "CODEX_HOME", "path": str(path),
            "identity": {"device": metadata.st_dev, "inode": metadata.st_ino}}


def _snapshot(workspace: Path, configuration: Path) -> tuple[dict[str, dict[str, object]], bytes]:
    configuration_bytes = read_bounded_regular_file(configuration, MAX_CONFIGURATION_BYTES)
    return workspace_snapshot(workspace), configuration_bytes


def _wait_for_ready(path: Path, nonce: str, seconds: int,
                    clock: Callable[[], float], sleep: Callable[[float], None]) -> None:
    deadline = clock() + seconds
    expected = nonce.encode("ascii")
    while True:
        if path_present(path):
            try:
                data = read_bounded_regular_file(path, MAX_READY_BYTES)
            except BoundedReadError as error:
                raise PreparationBlocked("native preparation ready file is invalid: " + error.reason.value,
                                         retain_sources=True) from error
            if data not in (expected, expected + b"\n"):
                raise PreparationBlocked("native preparation ready file does not contain the exact nonce",
                                         retain_sources=True)
            return
        remaining = deadline - clock()
        if remaining <= 0:
            raise PreparationBlocked("native preparation timed out before operator readiness; close the native session",
                                     retain_sources=True)
        sleep(min(0.1, remaining))


def _baseline(fixture: CompatibilityFixture) -> tuple[FixtureEvent, ...]:
    try:
        events = fixture.closed_observations()
    except FixtureError as error:
        raise PreparationBlocked("native preparation " + str(error), retain_sources=True) from error
    instances: dict[str, list[FixtureEvent]] = {}
    for event in events:
        instances.setdefault(event.instance, []).append(event)
        if event.event in _ACTIVITY:
            raise PreparationBlocked("native preparation contains tool or hook activity", retain_sources=True)
    for instance in instances.values():
        if (instance[0].event != "started" or
                any(event.sequence != sequence for sequence, event in enumerate(instance, 1)) or
                any(event.event == "eof" for event in instance[:-1])):
            raise PreparationBlocked("native preparation fixture journal sequence is invalid", retain_sources=True)
    if path_present(fixture.path / "effect.txt") or path_present(fixture.path / "disconnect.claim"):
        raise PreparationBlocked("native preparation contains a side effect or disconnect claim", retain_sources=True)
    return events


def run(inputs: PreparationInputs, wait_seconds: int | None, *,
        clock: Callable[[], float] = time.monotonic,
        sleep: Callable[[float], None] = time.sleep) -> tuple[FixtureEvent, ...]:
    """Return setup events to exclude from fresh proof; blocked gates retain sources.

    Invoke after all workspace initialization and before provider discovery or
    task admission. A no-option required cell blocks before publishing a gate.
    Once published, even an empty journal cannot prove an operator TUI closed.
    """
    seconds = validate_wait(wait_seconds)
    required = requires_preparation(inputs.provider, inputs.scenario, inputs.mode)
    if seconds is None:
        if required:
            raise PreparationBlocked("native project or hook approval requires --native-preparation-wait SECONDS before dispatch")
        return ()
    if inputs.provider != "codex:exec" or inputs.scenario not in _SCENARIOS:
        raise AcceptanceFailure("--native-preparation-wait applies only to controlled Codex MCP or hook scenarios")
    if inputs.mode not in {"read-only", "workspace-write"}:
        raise AcceptanceFailure("native preparation permission mode is invalid")
    if (inputs.scenario in {"hooks", "hooks-interactive"}) != (inputs.hook is not None):
        raise AcceptanceFailure("native preparation requires the exact declared hook selection for hook scenarios")

    try:
        workspace, output = _directory(inputs.workspace), _directory(inputs.output)
        if output.is_relative_to(workspace):
            raise AcceptanceFailure("native preparation output must be outside the workspace")
        configuration = inputs.configuration.resolve(strict=True)
        if not configuration.is_relative_to(workspace) or inputs.configuration.is_symlink():
            raise AcceptanceFailure("native preparation configuration must be a nonlink workspace file")
        before = _snapshot(workspace, configuration)
        profile = _profile_identity(inputs.codex_home)
    except AcceptanceFailure as error:
        raise PreparationBlocked(str(error)) from error
    except BoundedReadError as error:
        raise PreparationBlocked("native preparation configuration cannot be safely read: " + error.reason.value) from error
    except (OSError, RuntimeError) as error:
        raise PreparationBlocked("native preparation inputs cannot be safely observed") from error

    ready = output / READY_NAME
    hook = inputs.hook
    receipt = {
        "schema_version": 1,
        "workspace": str(workspace), "configuration": str(configuration),
        "hook": None if hook is None else {"event": hook.event, "matcher": hook.matcher, "kind": hook.kind},
        "nonce": inputs.fixture.nonce, "ready_path": str(ready),
        "codex_home": profile,
        "instructions": [
            "Open the installed Codex TUI at the canonical workspace above, using the SAME native profile.",
            "Approve the normal native project and, where selected, startup hook review. Do not send a model turn.",
            "Close the native TUI and its fixture connections BEFORE writing the exact nonce to ready_path (one final LF is allowed).",
            "Readiness only permits subsequent strict native proof; it does not prove approval or compatibility.",
            "Native trust records remain operator/provider-owned and retained; the driver does not audit or remove them.",
        ],
    }
    try:
        if path_present(ready):
            raise PreparationBlocked("native preparation ready file predates this gate", retain_sources=True)
        write_json(output / RECEIPT_NAME, receipt)
        _wait_for_ready(ready, inputs.fixture.nonce, seconds, clock, sleep)
        if _snapshot(workspace, configuration) != before:
            raise PreparationBlocked("native preparation workspace or configuration changed while waiting", retain_sources=True)
        return _baseline(inputs.fixture)
    except PreparationBlocked:
        raise
    except (OSError, RuntimeError, AcceptanceFailure, BoundedReadError, ValueError) as error:
        raise PreparationBlocked("native preparation observations are uncertain; retain fixture sources", retain_sources=True) from error
    except (KeyboardInterrupt, SystemExit) as error:
        raise PreparationBlocked("native preparation interrupted; operator session closure is unknown", retain_sources=True) from error
