"""Shared output bound, deadline and final wait for one captured control command."""

from __future__ import annotations

import os
import selectors
import struct
import subprocess
import time
from typing import IO, Callable

from scripts.acceptance.processes.control.contracts import BoundedCommandError
from scripts.acceptance.processes.control.contracts import BoundedCommandResult
from scripts.acceptance.processes.control.contracts import CommandFailure
from scripts.acceptance.processes.control.contracts import OutputSink


_BOUNDED_COMMAND_READ_SIZE = 64 * 1024


def validate_bounded_command_bounds(timeout: float, max_output: int) -> float:
    if not isinstance(timeout, (int, float)):
        raise ValueError("bounded command timeout must be finite and positive")
    try:
        timeout = float(timeout)
    except OverflowError:
        raise ValueError("bounded command timeout must be finite and positive") from None
    if not 0 < timeout < float("inf"):
        raise ValueError("bounded command timeout must be finite and positive")
    if not isinstance(max_output, int) or max_output < 0:
        raise ValueError("bounded command capture limit must be a nonnegative integer")
    return timeout


def _bounded_command_pending_bytes(pipe: IO[bytes]) -> int | None:
    """Inspect a pipe without adding bytes beyond the capture bound."""
    try:
        import fcntl
        import termios

        result = fcntl.ioctl(pipe.fileno(), termios.FIONREAD, struct.pack("I", 0))
        return struct.unpack("I", result)[0]
    except (ImportError, OSError, struct.error, AttributeError):
        return None


def _close_bounded_command_selector(
        selector: selectors.BaseSelector | None, failure: BaseException | None) -> None:
    if selector is not None:
        try:
            selector.close()
        except BaseException as close_error:
            if failure is not None:
                raise failure from close_error
            raise


def _read_bounded_command_chunk(
        process: subprocess.Popen[bytes], pipe: IO[bytes], room: int) -> bytes:
    """Read one ready chunk of at most ``room`` bytes; ``b""`` is this pipe's EOF.

    With no room left, any pending or further byte is an overflow.
    """
    if room == 0:
        pending = _bounded_command_pending_bytes(pipe)
        if pending is not None:
            if pending > 0:
                raise BoundedCommandError(CommandFailure.OUTPUT_EXCEEDED)
            chunk = b""
            if process.poll() is None:
                chunk = os.read(pipe.fileno(), 1)
            if chunk:
                raise BoundedCommandError(CommandFailure.OUTPUT_EXCEEDED)
            return b""
        read_size = 1
    else:
        read_size = min(_BOUNDED_COMMAND_READ_SIZE, room)
    chunk = os.read(pipe.fileno(), read_size)
    if len(chunk) > room:
        raise BoundedCommandError(CommandFailure.OUTPUT_EXCEEDED)
    return chunk


def drain_and_wait(
        process: subprocess.Popen[bytes], max_output: int, deadline: float,
        sink: OutputSink | None = None, *, capture_stderr: bool = False,
        max_stderr: int | None = None) -> BoundedCommandResult:
    """Drain every captured pipe to its EOF within its bound and the one deadline, then Wait."""
    stdout, stderr = process.stdout, (process.stderr if capture_stderr else None)
    if stdout is None or (capture_stderr and stderr is None):
        raise BoundedCommandError(CommandFailure.CAPTURE_UNAVAILABLE)
    captured, errors = bytearray(), bytearray()
    # Each still-open pipe and its receiver; a pipe leaves at its own EOF.
    receivers: dict[int, tuple[IO[bytes], Callable[[bytes], None]]] = {
        stdout.fileno(): (stdout, captured.extend if sink is None else sink)}
    if stderr is not None:
        receivers[stderr.fileno()] = (stderr, errors.extend)
    selector = None
    failure = None
    try:
        selector = selectors.DefaultSelector()
        for pipe, _receive in receivers.values():
            selector.register(pipe, selectors.EVENT_READ)
        used = dict.fromkeys(receivers, 0)
        while receivers:
            remaining = deadline - time.monotonic()
            if remaining <= 0:
                raise BoundedCommandError(CommandFailure.TIMEOUT)
            events = selector.select(remaining)
            if not events:
                if process.poll() is None:
                    raise BoundedCommandError(CommandFailure.TIMEOUT)
                continue
            for key, _mask in events:
                pipe, receive = receivers[key.fd]
                if max_stderr is None:
                    room = max_output - sum(used.values())
                else:
                    room = (max_output if pipe is stdout else max_stderr) - used[key.fd]
                chunk = _read_bounded_command_chunk(process, pipe, room)
                if chunk:
                    receive(chunk)
                    used[key.fd] += len(chunk)
                else:
                    selector.unregister(pipe)
                    del receivers[key.fd]
    except BaseException as error:
        failure = error
        raise
    finally:
        _close_bounded_command_selector(selector, failure)
    try:
        code = process.wait(timeout=max(0.0, deadline - time.monotonic()))
    except subprocess.TimeoutExpired:
        raise BoundedCommandError(CommandFailure.TIMEOUT) from None
    return BoundedCommandResult(code, bytes(captured), bytes(errors))
