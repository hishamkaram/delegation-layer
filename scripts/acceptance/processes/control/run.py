"""Own a finite control child through pipe release, bounded Wait and cleanup."""

from __future__ import annotations

if __name__ != "scripts.acceptance.processes.control.run":
    raise ImportError("Import shared owners through scripts.acceptance")

from pathlib import Path
import subprocess
import time
from typing import NoReturn

from scripts.acceptance.processes.control.capture import drain_and_wait, validate_bounded_command_bounds
from scripts.acceptance.processes.control.contracts import (
    BoundedCommandError, BoundedCommandResult, CommandFailure, OutputSink,
)
from scripts.acceptance.processes.diagnostics import note_cleanup_failures
from scripts.acceptance.processes.settlement import exited_before_reap


def _kill_wait_bounded_command(process: subprocess.Popen[bytes]) -> None:
    try:
        process.kill()
    except ProcessLookupError:
        pass  # Absence still requires the exact child's Wait below.
    finally:
        process.wait(timeout=1)


def _terminate_bounded_command(process: subprocess.Popen[bytes]) -> None:
    try:
        _kill_wait_bounded_command(process)
    except subprocess.TimeoutExpired:
        try:
            _kill_wait_bounded_command(process)
        except subprocess.TimeoutExpired:
            raise BoundedCommandError(CommandFailure.TERMINATION_TIMEOUT) from None


def _bounded_command_error(error: BaseException, code: int | None, capture: bool) -> BaseException:
    if isinstance(error, BoundedCommandError):
        # This operation enriches its original failure with the exact Wait result.
        error.exit_code = code
        return error
    if capture and isinstance(error, OSError):
        return BoundedCommandError(CommandFailure.CAPTURE_UNAVAILABLE, code)
    return error


def _abort_bounded_command(
        process: subprocess.Popen[bytes], primary: BaseException, capture: bool, *,
        deadline: float | None, timeout: float) -> NoReturn:
    try:
        if not exited_before_reap(
                lambda remaining: process.wait(timeout=remaining), primary, deadline=deadline, timeout=timeout):
            _terminate_bounded_command(process)
    except BaseException as cleanup_error:
        primary = _bounded_command_error(primary, process.returncode, capture)
        if process.returncode is None:
            reason = (cleanup_error.reason if isinstance(cleanup_error, BoundedCommandError)
                      else CommandFailure.TERMINATION_FAILED)
            raise BoundedCommandError(reason) from primary
        raise primary from cleanup_error
    error = _bounded_command_error(primary, process.returncode, capture)
    if error is not primary:
        raise error from None
    raise error


def _release_bounded_command_pipes(
        process: subprocess.Popen[bytes], *, capture: bool, capture_stderr: bool,
) -> list[tuple[str, BaseException]]:
    """Release both owned readers even on a capture fault, so blocked writers can finish."""
    pipes = (("stdout", process.stdout),) if capture else ()
    if capture_stderr:
        pipes += (("stderr", process.stderr),)
    faults: list[tuple[str, BaseException]] = []
    for label, pipe in pipes:
        if pipe is not None:
            try:
                pipe.close()
            except BaseException as close_error:
                faults.append((f"{label} pipe close", close_error))
    return faults


def _raise_pipe_faults(
        process: subprocess.Popen[bytes], faults: list[tuple[str, BaseException]],
        failure: BaseException | None) -> None:
    """Preserve the exact Wait outcome and any earlier capture failure."""
    if not faults:
        return
    (_label, first), *later = faults
    error = _bounded_command_error(first, process.returncode, True)
    note_cleanup_failures(error, later)
    if failure is not None:
        raise error from failure
    if error is not first:
        raise error from first
    raise error


def run_bounded_command(
        argv: list[str], environment: dict[str, str], *, max_output: int,
        capture: bool = False, capture_stderr: bool = False, timeout: float = 30,
        cwd: Path | None = None, sink: OutputSink | None = None,
        max_stderr: int | None = None) -> BoundedCommandResult:
    """Own one finite direct control child through capture, failure cleanup and Wait.

    This operation alone may terminate its direct release-control child. The
    Process/Processes natural-only policy and provider/native scopes are separate.
    Cleanup failures retain the primary exception through ordinary chaining;
    unavailable Wait proof reports a typed closure failure with no exit code.
    A ``sink`` receives the bounded stdout stream instead of an in-memory copy
    and requires ``capture``; the bound is still enforced before delivery.
    ``capture_stderr`` also requires ``capture`` and returns stderr separately in
    ``BoundedCommandResult.stderr``; the streams are never merged and share the
    one ``max_output`` bound (sink-delivered bytes included) and one deadline.
    ``max_stderr`` gives captured stderr its own bound instead, so that a
    diagnostic never takes room from an exactly sized stdout.
    """
    timeout = validate_bounded_command_bounds(timeout, max_output)
    if sink is not None and not capture:
        raise ValueError("bounded command sink requires capture")
    if capture_stderr and not capture:
        raise ValueError("bounded command stderr capture requires capture")
    if max_stderr is not None:
        if not capture_stderr:
            raise ValueError("bounded command stderr limit requires stderr capture")
        validate_bounded_command_bounds(timeout, max_stderr)
    try:
        process = subprocess.Popen(
            argv, env=environment, cwd=cwd, stdin=subprocess.DEVNULL,
            stdout=subprocess.PIPE if capture else subprocess.DEVNULL,
            stderr=subprocess.PIPE if capture_stderr else subprocess.DEVNULL,
        )
    except subprocess.TimeoutExpired:
        raise BoundedCommandError(CommandFailure.TIMEOUT) from None
    except OSError:
        raise BoundedCommandError(CommandFailure.START_FAILED) from None
    deadline = None
    try:
        deadline = time.monotonic() + timeout
        if capture:
            result = drain_and_wait(process, max_output, deadline, sink, capture_stderr=capture_stderr,
                                    max_stderr=max_stderr)
        else:
            try:
                code = process.wait(timeout=timeout)
            except subprocess.TimeoutExpired:
                raise BoundedCommandError(CommandFailure.TIMEOUT) from None
            result = BoundedCommandResult(code, b"")
    except BaseException as error:
        faults = _release_bounded_command_pipes(process, capture=capture, capture_stderr=capture_stderr)
        try:
            _abort_bounded_command(process, error, capture, deadline=deadline, timeout=timeout)
        except BaseException as final_error:
            _raise_pipe_faults(process, faults, final_error)
            raise
    faults = _release_bounded_command_pipes(process, capture=capture, capture_stderr=capture_stderr)
    _raise_pipe_faults(process, faults, None)
    return result
