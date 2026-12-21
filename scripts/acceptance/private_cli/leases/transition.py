"""Serialize historical fixture writes with the supervisor."""

from contextlib import ExitStack
from contextlib import contextmanager
from scripts.acceptance.processes.observation import wait_until
import fcntl
import os
import time


TRANSITION_LOCK_TIMEOUT_SECONDS = 30


@contextmanager
def private_fixture_transition(state):
    """Serialize historical fixture seeds with the production transition owner.

    Each lock waits up to TRANSITION_LOCK_TIMEOUT_SECONDS.
    """
    with _transition_locks(state, lambda: TRANSITION_LOCK_TIMEOUT_SECONDS) as supervisor:
        yield supervisor


@contextmanager
def private_fixture_transition_until(state, deadline):
    """Take the same transition lease with every lock wait bounded by one monotonic deadline.

    An expired deadline still makes one acquisition attempt per lock.
    """
    with _transition_locks(state, lambda: max(0.0, deadline - time.monotonic())) as supervisor:
        yield supervisor


@contextmanager
def _transition_locks(state, lock_timeout):
    supervisor = state / ".supervisor"
    with ExitStack() as owners:
        for name in ("transition.lock", "bootstrap.lock"):
            descriptor = os.open(supervisor / name, os.O_RDWR | os.O_NOFOLLOW)
            owners.callback(os.close, descriptor)

            def acquire():
                try:
                    fcntl.flock(descriptor, fcntl.LOCK_EX | fcntl.LOCK_NB)
                    return True
                except BlockingIOError:
                    return False

            wait_until(acquire, timeout=lock_timeout(), description="historical seed lifecycle lock")
        yield supervisor
