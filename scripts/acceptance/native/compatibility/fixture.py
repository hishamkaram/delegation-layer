"""Invocation data and independent observations for the controlled MCP fixture.

The caller supplies a live DirectoryOwner token and keeps it until Delegate has
closed every task using it. Providers launch these scripts with their installed
Python. This module neither launches children nor edits provider configuration.
"""

from __future__ import annotations

from dataclasses import dataclass
import json
from pathlib import Path
import re
import shlex
from typing import Literal

from scripts.acceptance.directories.operations import OwnedDirectory
from scripts.acceptance.evidence.bounded_files import read_bounded_regular_file


Era = Literal["legacy", "modern"]
Behavior = Literal["normal", "initialize-failure", "disconnect-once"]
HookEvent = Literal["PreToolUse", "PostToolUse"]
MAX_MESSAGE_BYTES = 16 * 1024
MAX_JOURNAL_BYTES = 32 * 1024
MAX_EVENTS = 128
MAX_INSTANCES = 32
TOOLS = frozenset({"compatibility_probe", "compatibility_write", "compatibility_hook"})
EVENTS = frozenset({
    "started", "initialize", "discover", "initialized", "list", "probe", "write",
    "hook", "call", "disconnect", "eof", "protocol-error",
})
_NONCE = re.compile(r"[0-9a-f]{32}\Z")
_JOURNAL = re.compile(r"(server|hook)-([0-9a-f]{32})\.jsonl\Z")


class FixtureError(ValueError):
    """The controlled fixture or its independent evidence is invalid."""


def nonce_text(value: str) -> str:
    if not isinstance(value, str) or _NONCE.fullmatch(value) is None:
        raise FixtureError("compatibility nonce must be 32 lowercase hexadecimal characters")
    return value


def object_record(value: object) -> dict[str, object]:
    if not isinstance(value, dict) or not all(isinstance(key, str) for key in value):
        raise FixtureError("fixture record must be a JSON object with string keys")
    return {key: item for key, item in value.items() if isinstance(key, str)}


def unique_record(pairs: list[tuple[str, object]]) -> dict[str, object]:
    result: dict[str, object] = {}
    for key, value in pairs:
        if key in result:
            raise FixtureError("duplicate fixture JSON field")
        result[key] = value
    return result


def parse_record(data: bytes) -> dict[str, object]:
    if len(data) > MAX_MESSAGE_BYTES:
        raise FixtureError("fixture message exceeds its byte bound")
    return object_record(json.loads(data, object_pairs_hook=unique_record))


@dataclass(frozen=True)
class FixtureEvent:
    instance: str
    pid: int
    sequence: int
    event: str
    tool: str | None
    phase: str | None
    outcome: str | None


def _event(value: object, instance: str, sequence: int) -> FixtureEvent:
    record = object_record(value)
    if set(record) != {"instance", "pid", "sequence", "event", "tool", "phase", "outcome"}:
        raise FixtureError("fixture journal fields are invalid")
    pid, recorded_sequence = record["pid"], record["sequence"]
    name, tool, phase, outcome = record["event"], record["tool"], record["phase"], record["outcome"]
    if (record["instance"] != instance or not isinstance(pid, int) or isinstance(pid, bool) or pid <= 0 or
            not isinstance(recorded_sequence, int) or isinstance(recorded_sequence, bool) or
            recorded_sequence != sequence or not isinstance(name, str) or name not in EVENTS or
            (tool is not None and (not isinstance(tool, str) or tool not in TOOLS)) or
            (phase is not None and (not isinstance(phase, str) or phase not in ("pre", "post"))) or
            (outcome is not None and (not isinstance(outcome, str) or outcome not in ("passed", "failed")))):
        raise FixtureError("fixture journal identity or value is invalid")
    return FixtureEvent(instance, pid, sequence, name, tool, phase, outcome)


@dataclass(frozen=True)
class CompatibilityFixture:
    directory: OwnedDirectory
    nonce: str

    def __post_init__(self) -> None:
        if not isinstance(self.directory, OwnedDirectory):
            raise FixtureError("compatibility fixture requires an owned directory")
        self.directory.assert_live()
        nonce_text(self.nonce)

    @property
    def path(self) -> Path:
        self.directory.assert_live()
        return self.directory.directory

    def _argv(self, python: Path, script: str) -> list[str]:
        if not python.is_absolute() or not python.is_file():
            raise FixtureError("fixture requires an installed absolute Python path")
        return [str(python), str(Path(__file__).with_name(script)),
                "--state", str(self.path), "--nonce", self.nonce]

    def mcp_registration(self, python: Path, *, era: Era = "legacy",
                         behavior: Behavior = "normal") -> dict[str, object]:
        if era not in ("legacy", "modern") or behavior not in (
                "normal", "initialize-failure", "disconnect-once"):
            raise FixtureError("unsupported controlled MCP behavior")
        argv = self._argv(python, "server.py") + ["--era", era, "--behavior", behavior]
        return {"command": argv[0], "args": argv[1:]}

    def command_hook_argv(self, python: Path, *, event: HookEvent,
                          fail: bool = True) -> list[str]:
        if event not in ("PreToolUse", "PostToolUse") or not isinstance(fail, bool):
            raise FixtureError("unsupported controlled hook behavior")
        return self._argv(python, "hook.py") + ["--event", event, "--result", "fail" if fail else "pass"]

    def hook_command(self, python: Path, *, event: HookEvent, fail: bool = True) -> str:
        return shlex.join(self.command_hook_argv(python, event=event, fail=fail))

    def observations(self) -> tuple[FixtureEvent, ...]:
        paths = sorted(self.path.glob("*.jsonl"))
        if len(paths) > MAX_INSTANCES:
            raise FixtureError("fixture has too many observed instances")
        events: list[FixtureEvent] = []
        for path in paths:
            match = _JOURNAL.fullmatch(path.name)
            if match is None:
                raise FixtureError("fixture journal name is invalid")
            lines = read_bounded_regular_file(path, MAX_JOURNAL_BYTES).splitlines()
            if not lines or len(lines) > MAX_EVENTS:
                raise FixtureError("fixture journal event count is invalid")
            for sequence, line in enumerate(lines, start=1):
                events.append(_event(parse_record(line), match.group(2), sequence))
        return tuple(events)

    def marker_bytes(self) -> bytes | None:
        path = self.path / "effect.txt"
        try:
            path.lstat()
        except FileNotFoundError:
            return None
        data = read_bounded_regular_file(path, 256)
        if data != (self.nonce + "\n").encode():
            raise FixtureError("fixture side-effect marker does not match the admitted nonce")
        return data
