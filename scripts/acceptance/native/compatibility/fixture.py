"""Invocation data and independent observations for the controlled MCP fixture.

The caller supplies a live DirectoryOwner token and keeps it until Delegate has
closed every task using it. Providers launch these scripts with their installed
Python. This module neither launches children nor edits provider configuration.
"""

from __future__ import annotations

from contextlib import ExitStack
from dataclasses import dataclass
import errno
import fcntl
import json
import os
from pathlib import Path
import re
import shlex
import stat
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
    "hook", "call", "disconnect", "eof", "protocol-error", "discovery-rejected", "reconnected",
})
_NONCE = re.compile(r"[0-9a-f]{32}\Z")
_JOURNAL = re.compile(r"(server|hook)-([0-9a-f]{32})\.jsonl\Z")
WRITER_LEASE: Literal["flock-v1"] = "flock-v1"


class FixtureError(ValueError):
    """The controlled fixture or its independent evidence is invalid."""


def nonce_text(value: str) -> str:
    if not isinstance(value, str) or _NONCE.fullmatch(value) is None:
        raise FixtureError("compatibility nonce must be 32 lowercase hexadecimal characters")
    return value


def read_nonce_marker(path: Path, nonce: str) -> bytes | None:
    """Read an existing controlled marker without treating unsafe input as absence."""
    nonce_text(nonce)
    try:
        path.lstat()
    except FileNotFoundError:
        return None
    data = read_bounded_regular_file(path, 256)
    if data != (nonce + "\n").encode():
        raise FixtureError("fixture marker does not match the admitted nonce")
    return data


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
    lease: Literal["flock-v1"] | None = None


def _event(value: object, instance: str, sequence: int) -> FixtureEvent:
    record = object_record(value)
    fields = {"instance", "pid", "sequence", "event", "tool", "phase", "outcome"}
    lease: Literal["flock-v1"] | None = None
    if sequence == 1 and "lease" in record:
        if record["lease"] != WRITER_LEASE:
            raise FixtureError("fixture writer lease protocol is invalid")
        lease = WRITER_LEASE
        fields.add("lease")
    if set(record) != fields:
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
    return FixtureEvent(instance, pid, sequence, name, tool, phase, outcome, lease)


def _journal_events(name: str, data: bytes, *, require_lease: bool = False) -> tuple[FixtureEvent, ...]:
    match = _JOURNAL.fullmatch(name)
    if match is None:
        raise FixtureError("fixture journal name is invalid")
    lines = data.splitlines()
    if not lines or len(lines) > MAX_EVENTS:
        raise FixtureError("fixture journal event count is invalid")
    events: list[FixtureEvent] = []
    for sequence, line in enumerate(lines, start=1):
        record = parse_record(line)
        if require_lease and sequence == 1 and record.get("lease") != WRITER_LEASE:
            raise FixtureError("fixture writer lease protocol is missing or invalid")
        events.append(_event(record, match.group(2), sequence))
    return tuple(events)


def _read_journal_descriptor(descriptor: int) -> bytes:
    """Read the exact locked regular-file descriptor within the journal bound."""
    chunks: list[bytes] = []
    remaining = MAX_JOURNAL_BYTES + 1
    while remaining:
        chunk = os.read(descriptor, min(4096, remaining))
        if not chunk:
            break
        chunks.append(chunk)
        remaining -= len(chunk)
    data = b"".join(chunks)
    if len(data) > MAX_JOURNAL_BYTES:
        raise FixtureError("fixture journal exceeds its byte bound")
    return data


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

    def _journal_paths(self) -> list[Path]:
        paths = sorted(self.path.glob("*.jsonl"))
        if len(paths) > MAX_INSTANCES:
            raise FixtureError("fixture has too many observed instances")
        if any(_JOURNAL.fullmatch(path.name) is None for path in paths):
            raise FixtureError("fixture journal name is invalid")
        return paths

    def observations(self) -> tuple[FixtureEvent, ...]:
        events: list[FixtureEvent] = []
        for path in self._journal_paths():
            events.extend(_journal_events(path.name, read_bounded_regular_file(path, MAX_JOURNAL_BYTES)))
        return tuple(events)

    def _journal_inventory(self) -> tuple[tuple[str, int, int], ...]:
        inventory: list[tuple[str, int, int]] = []
        for path in self._journal_paths():
            metadata = path.lstat()
            if not stat.S_ISREG(metadata.st_mode):
                raise FixtureError("fixture writer evidence is not an ordinary file")
            inventory.append((path.name, metadata.st_dev, metadata.st_ino))
        return tuple(inventory)

    def closed_observations(self) -> tuple[FixtureEvent, ...]:
        """Freeze setup evidence only after every fixture writer released its lease.

        This proves the controlled fixture's I/O ownership ended, not provider
        process or descendant closure. Old unstamped journals fail closed.
        """
        before = self._journal_inventory()
        with ExitStack() as leases:
            readers: list[tuple[str, int]] = []
            for name, device, inode in before:
                path = self.path / name
                descriptor = os.open(path, os.O_RDONLY | os.O_NOFOLLOW | os.O_NONBLOCK)
                leases.callback(os.close, descriptor)
                opened = os.fstat(descriptor)
                if not stat.S_ISREG(opened.st_mode) or (opened.st_dev, opened.st_ino) != (device, inode):
                    raise FixtureError("fixture writer lease identity changed")
                try:
                    fcntl.flock(descriptor, fcntl.LOCK_SH | fcntl.LOCK_NB)
                except OSError as error:
                    if error.errno in (errno.EACCES, errno.EAGAIN):
                        raise FixtureError("fixture writer is still active") from error
                    raise
                readers.append((name, descriptor))
            events: list[FixtureEvent] = []
            for name, descriptor in readers:
                events.extend(_journal_events(name, _read_journal_descriptor(descriptor), require_lease=True))
            if self._journal_inventory() != before:
                raise FixtureError("fixture writer inventory changed during observation")
            return tuple(events)

    def marker_bytes(self) -> bytes | None:
        return read_nonce_marker(self.path / "effect.txt", self.nonce)

    def disconnect_claimed(self) -> bool:
        return read_nonce_marker(self.path / "disconnect.claim", self.nonce) is not None
