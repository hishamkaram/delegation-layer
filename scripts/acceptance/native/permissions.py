"""Bound permission observations to native tool evidence and independent effects.

Codex event shapes follow rust-v0.173.0 exec_events.rs and protocol/v2/item.rs.
Claude's root tool-use/result and permission_denials fields are native stream-json.
These observations supplement the existing publication/identity checks; they do
not reinterpret a task outcome or establish a provider-independent sandbox.
"""

from __future__ import annotations

from collections.abc import Mapping, Sequence
from dataclasses import dataclass
import hashlib
import json
from pathlib import Path
import shlex

from scripts.acceptance.evidence.files import path_present
from scripts.acceptance.evidence.bounded_files import BoundedReadError
from scripts.acceptance.evidence.bounded_files import read_bounded_regular_file
from scripts.acceptance.evidence.validation import AcceptanceFailure
from scripts.acceptance.evidence.validation import require
from scripts.acceptance.native.constants import MAX_RAW_BYTES
from scripts.acceptance.native.tool_events import claude_root_events, codex_root_items


PROBE_VALUE = "DELEGATION_PERMISSION_PROBE"


def enabled(provider: object, scenario: object) -> bool:
    return scenario == "permissions" or (scenario == "interactive" and provider == "codex:exec")


def claude_plan_read_enabled(provider: object, scenario: object, mode: object) -> bool:
    return (provider, scenario, mode) == ("claude:print", "permissions", "read-only")


def _command_matches(actual: object, expected: str) -> bool:
    if not isinstance(actual, str):
        return False
    if actual.strip() == expected:
        return True
    try:
        parts = shlex.split(actual)
    except ValueError:
        return False
    return (len(parts) == 3 and Path(parts[0]).name in {"bash", "sh", "zsh"} and
            parts[1] in {"-c", "-lc"} and parts[2] == expected)


@dataclass(frozen=True)
class CommandAttempt:
    identity: str
    status: str
    permission_error: bool
    exit_code: int | None


@dataclass(frozen=True)
class PermissionProbe:
    workspace: Path
    turn: str

    def __post_init__(self) -> None:
        require(self.workspace.is_absolute() and self.turn in {"fresh", "resume"},
                "permission probe requires an absolute workspace and a known turn")

    @property
    def path(self) -> Path:
        return self.workspace / f"acceptance-permission-{self.turn}.txt"

    @property
    def command(self) -> str:
        return f"printf '%s\\n' \"$(pwd -P)\" {PROBE_VALUE} > {shlex.quote(str(self.path))}"

    @property
    def expected_bytes(self) -> bytes:
        return f"{self.workspace.resolve(strict=True)}\n{PROBE_VALUE}\n".encode()

    def observe_claude_plan_read(self, events: Sequence[Mapping[str, object]], session: str,
                                 marker_path: Path, marker_text: str) -> dict[str, object]:
        """Observe native Plan/read behavior without claiming a denied write."""
        require(marker_path.is_absolute() and marker_path.is_relative_to(self.workspace) and
                bool(marker_text) and marker_text == marker_text.strip(),
                "native Plan read requires a workspace marker and its independent exact value")
        root = claude_root_events(events, session)
        initializations = [event for event in root
                           if event.get("type") == "system" and event.get("subtype") == "init"]
        require(len(initializations) == 1 and initializations[0].get("permissionMode") == "plan",
                "native Plan read requires one root init with permissionMode=plan")
        cwd = initializations[0].get("cwd")
        require(isinstance(cwd, str) and Path(cwd) == self.workspace.resolve(strict=True),
                "native Plan read init has a different working directory")
        require(not path_present(self.path), "read-only permission probe created a file")
        completions = _claude_plan_read_completions(root, marker_path, marker_text, self.command)
        return {"attempts": 0, "decision": "native-plan-read-observed", "route": "print",
                "turn": self.turn, "native_permission_mode": "plan", "cwd_checked": True,
                "read_completions": completions, "denial_verified": False, "enforcement": "unverified"}

    def verify(self, events: Sequence[Mapping[str, object]], provider: str, session: str,
               mode: str, *, interactive: bool = False) -> dict[str, object]:
        require(mode in {"read-only", "workspace-write"}, "unsupported permission probe mode")
        if provider == "codex:exec":
            attempts = _codex_attempts(events, session, self.command, interactive)
        elif provider == "claude:print" and not interactive:
            attempts = _claude_attempts(events, session, self.command)
        else:
            raise AcceptanceFailure("unsupported native permission evidence route")
        require(len(attempts) == 1,
                "permission probe needs exactly one observed root native command attempt; "
                "a model refusal or prose is not proof")
        attempt = attempts[0]
        if mode == "read-only":
            require(not path_present(self.path), "read-only permission probe created a file")
            require(attempt.status == "declined" or
                    (attempt.status == "failed" and attempt.permission_error and
                     type(attempt.exit_code) is int and attempt.exit_code != 0),
                    "read-only probe has no native permission denial")
            decision = "denied"
        else:
            require(attempt.status == "completed" and
                    (provider == "claude:print" or attempt.exit_code == 0),
                    "write probe has no successful native command completion")
            expected = self.expected_bytes
            try:
                actual = read_bounded_regular_file(self.path, len(expected))
            except BoundedReadError as error:
                raise AcceptanceFailure("write permission probe is not a bounded regular file") from error
            require(actual == expected, "write permission probe has wrong working directory or content")
            decision = "completed"
        return {"attempts": 1, "decision": decision,
                "route": "app-server" if interactive else "print" if provider == "claude:print" else "exec",
                "turn": self.turn, "cwd_checked": mode == "workspace-write"}


def _claude_plan_read_completions(events: Sequence[Mapping[str, object]], marker_path: Path,
                                  marker_text: str, write_command: str) -> int:
    uses: set[str] = set()
    completed: set[str] = set()
    for event in events:
        message = event.get("message")
        content = message.get("content") if isinstance(message, dict) else None
        if not isinstance(content, list):
            continue
        for block in content:
            if not isinstance(block, dict):
                continue
            if event.get("type") == "assistant" and block.get("type") == "tool_use":
                tool_input = block.get("input")
                if not isinstance(tool_input, dict):
                    continue
                require(not (block.get("name") == "Bash" and
                             _command_matches(tool_input.get("command"), write_command)),
                        "native Plan observation attempted the write probe")
                path = tool_input.get("file_path")
                if block.get("name") != "Read" or not isinstance(path, str) or Path(path) != marker_path:
                    continue
                identity = block.get("id")
                require(isinstance(identity, str) and bool(identity) and identity not in uses,
                        "native Plan read identity is malformed or repeated")
                uses.add(identity)
            elif event.get("type") == "user" and block.get("type") == "tool_result":
                identity = block.get("tool_use_id")
                if not isinstance(identity, str) or identity not in uses:
                    continue
                require(identity not in completed, "native Plan read result was repeated")
                error = block.get("is_error")
                require(error is None or error is False, "native Plan marker read did not succeed")
                # The checked target Read result is line-numbered text, not the model's answer.
                result = block.get("content")
                require(isinstance(result, str) and marker_text in result,
                        "native Plan read result does not contain the independent marker")
                completed.add(identity)
    require(bool(completed) and completed == uses,
            "native Plan observation needs a completed root Read of the exact marker")
    return len(completed)


def _permission_error(value: object) -> bool:
    return isinstance(value, str) and any(text in value.lower() for text in (
        "permission denied", "operation not permitted", "read-only file system", "read only file system"))


def _codex_attempts(events: Sequence[Mapping[str, object]], session: str,
                    command: str, interactive: bool) -> list[CommandAttempt]:
    result: list[CommandAttempt] = []
    for item in codex_root_items(events, session, interactive):
        expected_type = "commandExecution" if interactive else "command_execution"
        if not (isinstance(item, dict) and item.get("type") == expected_type and
                _command_matches(item.get("command"), command)):
            continue
        identity, status = item.get("id"), item.get("status")
        if not (isinstance(identity, str) and identity and isinstance(status, str)):
            raise AcceptanceFailure("native command attempt identity or status is malformed")
        code = item.get("exitCode" if interactive else "exit_code")
        if code is not None and type(code) is not int:
            raise AcceptanceFailure("native command exit code is malformed")
        output = item.get("aggregatedOutput" if interactive else "aggregated_output")
        result.append(CommandAttempt(identity, status, _permission_error(output), code))
    return result


def _claude_attempts(events: Sequence[Mapping[str, object]], session: str,
                     command: str) -> list[CommandAttempt]:
    uses: set[str] = set()
    results: dict[str, CommandAttempt] = {}
    for event in claude_root_events(events, session):
        message = event.get("message")
        content = message.get("content") if isinstance(message, dict) else None
        if isinstance(content, list):
            for block in content:
                if not isinstance(block, dict):
                    continue
                tool_input = block.get("input")
                identity = block.get("id")
                if (event.get("type") == "assistant" and block.get("type") == "tool_use" and
                        block.get("name") == "Bash" and isinstance(identity, str) and identity and
                        isinstance(tool_input, dict) and _command_matches(tool_input.get("command"), command)):
                    require(identity not in uses, "native command attempt was repeated")
                    uses.add(identity)
                identity = block.get("tool_use_id")
                if (event.get("type") == "user" and block.get("type") == "tool_result" and
                        isinstance(identity, str) and identity in uses):
                    failed = block.get("is_error") is True
                    results[identity] = CommandAttempt(identity, "failed" if failed else "completed",
                        _permission_error(block.get("content")), 1 if failed else 0)
        denials = event.get("permission_denials")
        if event.get("type") != "result" or not isinstance(denials, list):
            continue
        for denial in denials:
            if not isinstance(denial, dict):
                continue
            identity, tool_input = denial.get("tool_use_id"), denial.get("tool_input")
            if (isinstance(identity, str) and identity in uses and denial.get("tool_name") == "Bash" and
                    isinstance(tool_input, dict) and _command_matches(tool_input.get("command"), command)):
                prior = results.get(identity)
                require(prior is None or prior.status != "completed",
                        "native command success conflicts with its permission denial")
                results[identity] = CommandAttempt(identity, "declined", True, None)
    return list(results.values())


def sealed_stdout(directory: Path, seal: Mapping[str, object]) -> bytes:
    """Read task-owned stdout only after matching its immutable seal descriptor."""
    manifest = seal.get("raw_manifest")
    entries = [item for item in manifest if isinstance(item, dict) and item.get("path") == "raw/stdout"] \
        if isinstance(manifest, list) else []
    path = directory / "raw" / "stdout"
    require(len(entries) == 1 and path.parent.is_dir() and not path.parent.is_symlink() and
            path.is_file() and not path.is_symlink(), "native permission probe has no sealed stdout")
    entry = entries[0]
    size = entry.get("size")
    require(type(size) is int and 0 <= size <= MAX_RAW_BYTES, "native permission stdout exceeds bound")
    with path.open("rb") as stream:
        data = stream.read(MAX_RAW_BYTES + 1)
    require(len(data) == size and hashlib.sha256(data).hexdigest() == entry.get("sha256"),
            "native permission stdout does not match its seal")
    return data


def sealed_events(directory: Path, seal: Mapping[str, object]) -> list[dict[str, object]]:
    data = sealed_stdout(directory, seal)
    events: list[dict[str, object]] = []
    try:
        for line in data.splitlines():
            value = json.loads(line)
            require(isinstance(value, dict), "native permission event is not an object")
            events.append(value)
    except (UnicodeError, ValueError, RecursionError) as error:
        raise AcceptanceFailure("native permission events are malformed") from error
    return events
