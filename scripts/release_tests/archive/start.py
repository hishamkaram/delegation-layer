"""Refuse only a specified subprocess launch and retain the original fault."""

from __future__ import annotations

from collections.abc import Callable, Mapping
from pathlib import Path
import subprocess
from typing import IO, TypedDict, Unpack


class PopenOptions(TypedDict, total=False):
    cwd: str | Path | None
    env: Mapping[str, str] | None
    stdin: int | IO[bytes] | None
    stdout: int | IO[bytes] | None
    stderr: int | IO[bytes] | None
    shell: bool
    close_fds: bool
    start_new_session: bool


def delegate_version(argv: list[str]) -> bool:
    return Path(argv[0]).name == "delegate" and argv[1:2] == ["version"]


class StartFault:
    """Refuses each selected child start with ``failure``; every other child launches for real.

    The canonical bounded runner waits for every child it started, so a known ``returncode`` on
    each launched child plus zero selected starts is the test's own proof that none can still write.
    """

    def __init__(self, selected: Callable[[list[str]], bool], failure: Exception):
        self.selected = selected
        self.failure = failure
        self.popen = subprocess.Popen
        self.refused: list[list[str]] = []
        self.launched: list[subprocess.Popen[bytes]] = []

    def __call__(self, argv: list[str], **options: Unpack[PopenOptions]) -> subprocess.Popen[bytes]:
        if self.selected(argv):
            self.refused.append(argv)
            raise self.failure
        process = self.popen(argv, **options)
        self.launched.append(process)
        return process

    def closed(self) -> bool:
        return len(self.refused) == 1 and all(child.returncode is not None for child in self.launched)
