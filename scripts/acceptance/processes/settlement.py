"""Natural exit proof for a directly started, finite acceptance control child."""

import subprocess
import time
from collections.abc import Callable


def exited_before_reap(
        wait: Callable[[float], int], primary: BaseException, *,
        deadline: float | None, timeout: float | None) -> bool:
    """After releasing owned endpoints, only a timed-out Wait permits emergency cleanup.

    Neither a failed capture nor an expired clock is proof that the child still runs.
    Even an exhausted budget gets a nonblocking observation. An interrupted wait
    keeps the same deadline, and an observation fault never authorizes a signal.
    """
    if deadline is None:
        # A signal may interrupt the first clock read after a successful spawn.
        if timeout is None:
            raise RuntimeError("control child Wait has no budget")
        deadline = time.monotonic() + timeout
    while True:
        remaining = max(0.0, deadline - time.monotonic())
        try:
            status = wait(remaining)
        except subprocess.TimeoutExpired:
            return False
        except (InterruptedError, KeyboardInterrupt) as error:
            if remaining == 0:
                raise
            primary.add_note(f"control child Wait interrupted: {type(error).__name__}")
            continue
        if not isinstance(status, int):
            raise RuntimeError("control child Wait did not return an exit status")
        return True
