"""Run every Python test below scripts, several test modules at a time."""

from __future__ import annotations

import argparse
import os
from pathlib import Path
import signal
import sys
import time
from types import FrameType
from typing import NoReturn

REPOSITORY = Path(__file__).resolve().parents[2]
if __package__ in (None, ""):
    sys.path[0] = str(REPOSITORY)

from scripts.parallel_tests.execution import run_modules
from scripts.parallel_tests.selection import SelectionError, discover

MAX_WORKERS = 4  # The largest hosted runner; more would starve tests that measure real time.
REPORT_SECONDS = 300  # Several times the slowest module, so only a stuck one is reported.


def _interrupted(number: int, _frame: FrameType | None) -> NoReturn:
    # Ending the modules and showing their output takes a few seconds at most; a repeat must not cut it short.
    signal.signal(signal.SIGINT, signal.SIG_IGN)
    signal.signal(signal.SIGTERM, signal.SIG_IGN)
    if number == signal.SIGINT:
        raise KeyboardInterrupt
    sys.exit(128 + number)


def main() -> int:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--workers", type=int, default=min(os.cpu_count() or 1, MAX_WORKERS))
    parser.add_argument("--list", action="store_true", help="print the selected modules without running them")
    args = parser.parse_args()
    if args.workers < 1:
        parser.error("--workers must be at least 1")
    try:
        modules = discover(REPOSITORY / "scripts")
    except SelectionError as error:
        print(f"Python test discovery failed: {error}", file=sys.stderr)
        return 1
    if args.list:
        print("\n".join(modules))
        return 0
    started = time.monotonic()
    for number in (signal.SIGINT, signal.SIGTERM):
        signal.signal(number, _interrupted)
    failed = run_modules(modules, REPOSITORY, args.workers, REPORT_SECONDS)
    print(f"{len(modules)} test modules, {len(failed)} failed, {args.workers} at a time, "
          f"{time.monotonic() - started:.0f}s")
    for module in failed:
        print(f"FAILED {module}; repeat with: python3 -m unittest -v {module}")
    return 1 if failed else 0


if __name__ == "__main__":
    raise SystemExit(main())
