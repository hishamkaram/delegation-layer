"""Run test modules in separate processes, several at a time."""

from __future__ import annotations

from collections.abc import Iterator, Sequence
from concurrent.futures import ThreadPoolExecutor, as_completed
from dataclasses import dataclass
from pathlib import Path
import subprocess
import sys
import tempfile
import time


@dataclass(frozen=True)
class ModuleResult:
    module: str
    exit_code: int
    seconds: float
    output: str


def run_module(module: str, directory: Path) -> ModuleResult:
    """One ordinary ``python3 -m unittest`` run of ``module``; its exit code decides the result."""
    print(f"START {module}", flush=True)  # A module that hangs is one that started and never finished.
    started = time.monotonic()
    # A file, unlike a pipe, does not keep this waiting for a process the module left behind.
    with tempfile.TemporaryFile() as output:
        exit_code = subprocess.run([sys.executable, "-m", "unittest", "-v", module], cwd=directory, check=False,
                                   stdin=subprocess.DEVNULL, stdout=output, stderr=subprocess.STDOUT).returncode
        output.seek(0)
        text = output.read().decode("utf-8", "replace")
    return ModuleResult(module, exit_code, time.monotonic() - started, text)


def run_modules(modules: Sequence[str], directory: Path, workers: int) -> Iterator[ModuleResult]:
    """Run each module exactly once and yield its result when it ends."""
    with ThreadPoolExecutor(workers) as pool:
        futures = [pool.submit(run_module, module, directory) for module in modules]
        try:
            for future in as_completed(futures):
                yield future.result()
        finally:
            pool.shutdown(wait=False, cancel_futures=True)  # Nothing new starts after an interruption.
