"""Run test modules in separate processes, several at a time."""

from __future__ import annotations

from collections import deque
from collections.abc import Sequence
from dataclasses import dataclass, field
import os
from pathlib import Path
import subprocess
import sys
import tempfile
import time
from typing import IO

POLL_SECONDS = 0.02
STOP_SECONDS = 5  # For a module that was asked to end.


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


def _start(module: str, directory: Path) -> _Running:
    """One ordinary ``python3 -m unittest`` run of ``module``; its exit code decides the result."""
    # A file, unlike a pipe, does not keep this waiting for a process the module left behind.
    output = tempfile.TemporaryFile()
    process = subprocess.Popen([sys.executable, "-m", "unittest", "-v", module], cwd=directory,
                               stdin=subprocess.DEVNULL, stdout=output, stderr=subprocess.STDOUT)
    _write(f"START {module}")
    return _Running(module, process, output)


def _report_long_run(running: _Running, report_seconds: float) -> None:
    """Show where a module is while it still runs, because a killed job prints nothing more."""
    if running.seconds() < report_seconds * (running.reports + 1):
        return
    running.reports += 1
    tail = "\n".join(running.text().splitlines()[-20:])
    _write(f"STILL RUNNING {running.module} after {running.seconds():.0f}s; its last output:\n{tail}")


def _stop_module(process: subprocess.Popen[bytes], patience: float) -> None:
    """End this direct child and wait for it; ``patience`` is how long it may first end by itself."""
    try:
        process.wait(patience)
    except subprocess.TimeoutExpired:
        process.terminate()
        try:
            process.wait(STOP_SECONDS)
        except subprocess.TimeoutExpired:
            process.kill()
            process.wait()


def run_modules(modules: Sequence[str], directory: Path, workers: int, report_seconds: float) -> list[str]:
    """Run each module exactly once and return the failed ones. No module outlives this call."""
    waiting = deque(modules)
    running: list[_Running] = []
    failed: list[str] = []
    deadline = 0.0
    try:
        while waiting or running:
            while waiting and len(running) < workers:
                running.append(_start(waiting.popleft(), directory))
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
        # A terminal interrupts the modules too, and their tests then clean up.
        deadline = time.monotonic() + STOP_SECONDS
        raise
    finally:
        for module in running:
            _stop_module(module.process, max(0.0, deadline - time.monotonic()))
            module.close("STOPPED")
    return failed
