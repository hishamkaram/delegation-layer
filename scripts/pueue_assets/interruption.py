"""Restore installer-specific signal handlers on every exit."""

from __future__ import annotations

from collections.abc import Generator
from contextlib import contextmanager
import signal
from types import FrameType


class InstallInterrupted(Exception):
    def __init__(self, number: int) -> None:
        super().__init__(f"installation interrupted by signal {number}")
        self.number = number


def interrupt_install(number: int, frame: FrameType | None) -> None:
    raise InstallInterrupted(number)


@contextmanager
def installation_signals() -> Generator[None, None, None]:
    # These are handlers for this installer, never signals sent to another actor.
    previous = []
    try:
        for number in (signal.SIGTERM, signal.SIGHUP):
            previous.append((number, signal.signal(number, interrupt_install)))
        yield
    finally:
        for number, handler in reversed(previous):
            signal.signal(number, handler)
