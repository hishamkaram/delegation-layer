"""Run one test module that ends itself once the runner that started it is gone."""

from __future__ import annotations

import os
import runpy
import signal
import sys
import threading

ENTRY = "scripts.parallel_tests.module"
RUNNER_GONE = 70


def _end_with_runner(lifeline: int) -> None:
    # Signals stay with the main thread, whose waits the tests expect them to interrupt.
    signal.pthread_sigmask(signal.SIG_BLOCK, signal.valid_signals())
    os.read(lifeline, 1)  # Nothing is ever written: this returns when the runner closes its end or dies.
    os.write(sys.__stderr__.fileno(), b"\nThis module ended itself: its test runner is gone, or a test closed the "
                                      b"runner's pipe.\n")
    os._exit(RUNNER_GONE)


def main() -> None:
    lifeline, module = int(sys.argv[1]), sys.argv[2]
    os.set_inheritable(lifeline, False)  # A process the tests start must not see it.
    threading.Thread(target=_end_with_runner, args=(lifeline,), name="runner lifeline", daemon=True).start()
    sys.argv = ["unittest", "-v", module]
    runpy.run_module("unittest", run_name="__main__", alter_sys=True)


if __name__ == "__main__":
    main()
