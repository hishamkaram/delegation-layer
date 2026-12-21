"""Finite control input bounds, output, and Wait evidence."""

from __future__ import annotations

from dataclasses import dataclass
from enum import Enum
from typing import Protocol


class OutputSink(Protocol):
    """Consumer-owned receiver of a bounded command's stdout, in arrival order.

    The command owner never retains delivered bytes. A sink refuses output by
    raising ``OSError``. The owner releases both capture pipes, waits within the
    remaining budget and only force-reaps after a timeout. A proven Wait
    accompanies ``command_capture_unavailable`` with the exact exit code.
    Unproven closure is a separate failure. Other exceptions keep their cause.
    """

    def __call__(self, chunk: bytes, /) -> None:
        ...


@dataclass(frozen=True)
class BoundedCommandResult:
    """``output`` is empty when a sink received the stdout bytes instead.

    ``stderr`` is the separately captured error stream; it stays empty unless the
    command was run with ``capture_stderr``. A sink never receives it.
    """

    exit_code: int
    output: bytes
    stderr: bytes = b""


class CommandFailure(Enum):
    START_FAILED = "command_start_failed"
    TIMEOUT = "command_timeout"
    TERMINATION_TIMEOUT = "command_termination_timeout"
    TERMINATION_FAILED = "command_termination_failed"
    CAPTURE_UNAVAILABLE = "command_capture_unavailable"
    OUTPUT_EXCEEDED = "command_output_exceeded"


class BoundedCommandError(Exception):
    def __init__(self, reason: CommandFailure, exit_code: int | None = None):
        super().__init__(reason.value)
        self.reason = reason
        self.exit_code = exit_code


def command_closure_unproven(error: BaseException) -> bool:
    """Read the existing child owner's closure verdict through wrapping exceptions."""
    visited: set[int] = set()

    def unproven(failure: BaseException) -> bool:
        if id(failure) in visited:
            return False
        visited.add(id(failure))
        if isinstance(failure, BoundedCommandError):
            # An exact Wait result is authoritative even if cleanup also failed.
            if failure.exit_code is not None:
                return False
            if failure.reason in (CommandFailure.TERMINATION_FAILED, CommandFailure.TERMINATION_TIMEOUT):
                return True
            # A capture close fault can wrap a failed Wait without providing a status.
        if isinstance(failure, BaseExceptionGroup):
            return any(unproven(child) for child in failure.exceptions)
        cause = failure.__cause__
        if cause is None and not failure.__suppress_context__:
            cause = failure.__context__
        return cause is not None and unproven(cause)

    return unproven(error)
