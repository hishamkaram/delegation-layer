"""Bounded fixture files; the enclosing acceptance owns directory lifetime."""

from __future__ import annotations

import fcntl
import json
import os
from pathlib import Path
import uuid

from scripts.acceptance.native.compatibility.fixture import (
    EVENTS, MAX_EVENTS, MAX_JOURNAL_BYTES, TOOLS, WRITER_LEASE, FixtureError, nonce_text, read_nonce_marker,
)


class Journal:
    def __init__(self, path: Path, nonce: str, kind: str) -> None:
        nonce_text(nonce)
        if not path.is_absolute() or path.resolve() != path or kind not in ("server", "hook"):
            raise FixtureError("fixture state must be an existing absolute canonical directory")
        self.root = os.open(path, os.O_RDONLY | os.O_DIRECTORY | os.O_NOFOLLOW)
        self.instance = uuid.uuid4().hex
        self.sequence = 0
        self.size = 0
        self.nonce = nonce
        self.path = path
        self.file = -1
        try:
            name = kind + "-" + self.instance + ".jsonl"
            self.file = os.open(name,
                                os.O_WRONLY | os.O_CREAT | os.O_EXCL | os.O_NOFOLLOW,
                                0o600, dir_fd=self.root)
            fcntl.flock(self.file, fcntl.LOCK_EX | fcntl.LOCK_NB)
        except BaseException:
            try:
                if self.file >= 0:
                    os.close(self.file)
            finally:
                os.close(self.root)
            raise

    def __enter__(self) -> Journal:
        return self

    def __exit__(self, *_error: object) -> None:
        try:
            os.close(self.root)
        finally:
            os.close(self.file)

    def record(self, event: str, *, tool: str | None = None,
               phase: str | None = None, outcome: str | None = None) -> None:
        if (event not in EVENTS or (tool is not None and tool not in TOOLS) or
                phase not in (None, "pre", "post") or outcome not in (None, "passed", "failed")):
            raise FixtureError("fixture journal event is invalid")
        record: dict[str, object] = {
            "instance": self.instance, "pid": os.getpid(), "sequence": self.sequence + 1,
            "event": event, "tool": tool, "phase": phase, "outcome": outcome,
        }
        if self.sequence == 0:
            record["lease"] = WRITER_LEASE
        data = (json.dumps(record, separators=(",", ":")) + "\n").encode()
        if self.sequence >= MAX_EVENTS or self.size + len(data) > MAX_JOURNAL_BYTES:
            raise FixtureError("fixture journal exceeded its bound")
        self._write(self.file, data)
        self.sequence += 1
        self.size += len(data)

    @staticmethod
    def _write(descriptor: int, data: bytes) -> None:
        remaining = memoryview(data)
        while remaining:
            written = os.write(descriptor, remaining)
            if written <= 0:
                raise OSError("fixture file write made no progress")
            remaining = remaining[written:]

    def create_once(self, name: str) -> bool:
        if name not in ("effect.txt", "disconnect.claim"):
            raise FixtureError("fixture file name is invalid")
        try:
            descriptor = os.open(name, os.O_WRONLY | os.O_CREAT | os.O_EXCL | os.O_NOFOLLOW,
                                 0o600, dir_fd=self.root)
        except FileExistsError:
            return False
        try:
            self._write(descriptor, (self.nonce + "\n").encode())
        finally:
            os.close(descriptor)
        return True

    def disconnect_claimed(self) -> bool:
        """Derive reconnect evidence from the original validated one-shot claim."""
        return read_nonce_marker(self.path / "disconnect.claim", self.nonce) is not None
