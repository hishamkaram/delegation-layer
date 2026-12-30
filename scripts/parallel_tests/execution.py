"""Run test modules in separate processes, several at a time."""

from __future__ import annotations

from collections import deque
from collections.abc import Sequence
from dataclasses import dataclass, field
import os
from pathlib import Path
import re
import subprocess
import sys
import tempfile
import time
from typing import IO

from scripts.parallel_tests import module as module_entry

POLL_SECONDS = 0.02
STOP_SECONDS = 5
SHOWN_LINES = 20
TEST_NAME = re.compile(r"^(\w+) \([^()]+\.\1\)")  # "test_x (package.module.Class.test_x)"


@dataclass
class _Running:
    module: str
    process: subprocess.Popen[bytes]
    output: IO[bytes]
    started: float = field(default_factory=time.monotonic)
    reports: int = 0

    def seconds(self) -> float:
        return time.monotonic() - self.started

    def text(self) -> str:
        """Everything written so far. The module shares this file's position, so read without moving it."""
        descriptor = self.output.fileno()
        return os.pread(descriptor, os.fstat(descriptor).st_size, 0).decode("utf-8", "replace")

    def close(self, verdict: str) -> None:
        text = self.text()
        self.output.close()
        _write(f"{text}{'' if text.endswith(chr(10)) or not text else chr(10)}"
               f"END {self.module}: {verdict} in {self.seconds():.1f}s")


def _write(text: str) -> None:
    sys.stdout.write(text + "\n")
    sys.stdout.flush()


def _start(module: str, directory: Path, lifeline: int) -> _Running:
    """One ordinary ``python3 -m unittest`` run of ``module``; its exit code decides the result."""
    # A file, unlike a pipe, does not keep this waiting for a process the module left behind.
    output = tempfile.TemporaryFile()
    process = subprocess.Popen([sys.executable, "-m", module_entry.ENTRY, str(lifeline), module], cwd=directory,
                               stdin=subprocess.DEVNULL, stdout=output, stderr=subprocess.STDOUT, pass_fds=(lifeline,))
    return _Running(module, process, output)


def _recent(text: str) -> str:
    """The last lines, and always the last test that started."""
    lines = text.splitlines()
    first_shown = max(0, len(lines) - SHOWN_LINES)
    name = next((index for index in range(len(lines) - 1, -1, -1) if TEST_NAME.match(lines[index])), first_shown)
    return "\n".join([*lines[name:name + 1], "...", *lines[first_shown:]] if name < first_shown else lines[first_shown:])


def _report_long_run(running: _Running, report_seconds: float) -> None:
    """Show where a module is while it still runs, because a killed job prints nothing more."""
    if running.seconds() < report_seconds * (running.reports + 1):
        return
    running.reports += 1
    _write(f"STILL RUNNING {running.module} after {running.seconds():.0f}s; its last output:\n{_recent(running.text())}")


def _settle(running: Sequence[_Running], seconds: float) -> None:
    deadline = time.monotonic() + seconds
    while time.monotonic() < deadline and any(module.process.poll() is None for module in running):
        time.sleep(POLL_SECONDS)


def run_modules(modules: Sequence[str], directory: Path, workers: int, report_seconds: float) -> list[str]:
    """Run each module exactly once and return the failed ones.

    Every module holds the reading end of one pipe and ends itself when the only
    writing end closes. That end belongs to this process, so modules end with
    it, however it ends. Only a module inside native code that keeps Python's
    interpreter lock ends later, when that code returns.
    """
    waiting = deque(modules)
    running: list[_Running] = []
    failed: list[str] = []
    lifeline, runner_end = os.pipe()
    try:
        while waiting or running:
            while waiting and len(running) < workers:
                running.append(_start(waiting.popleft(), directory, lifeline))
                _write(f"START {running[-1].module}")
            for module in list(running):
                exit_code = module.process.poll()
                if exit_code is None:
                    _report_long_run(module, report_seconds)
                    continue
                running.remove(module)
                if exit_code != 0:
                    failed.append(module.module)
                module.close("ok" if exit_code == 0 else f"FAILED (exit {exit_code})")
            time.sleep(POLL_SECONDS)
    except KeyboardInterrupt:
        _settle(running, STOP_SECONDS)  # A terminal interrupts the modules too, and their tests then clean up.
        raise
    finally:
        os.close(runner_end)
        _settle(running, STOP_SECONDS)
        os.close(lifeline)
        for module in running:
            module.close("STOPPED" if module.process.poll() is not None else "DID NOT STOP")
    return failed
