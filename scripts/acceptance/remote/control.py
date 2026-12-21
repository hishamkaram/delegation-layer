"""Bounded local commands for the SSH acceptance fixture."""

from __future__ import annotations
from pathlib import Path
from typing import Mapping
from scripts.acceptance.processes.control.run import run_bounded_command
from scripts.acceptance.processes.control.contracts import BoundedCommandResult
from scripts.acceptance.remote.errors import AcceptanceError


REPOSITORY = Path(__file__).resolve().parents[3]


def command(
    argv: list[str], environment: Mapping[str, str], *, timeout: float = 45
) -> BoundedCommandResult:
    return run_bounded_command(
        argv,
        dict(environment),
        timeout=timeout,
        max_output=1024 * 1024,
        capture=True,
        capture_stderr=True,
        cwd=REPOSITORY,
    )


def checked(
    argv: list[str], environment: Mapping[str, str], *, timeout: float = 45
) -> bytes:
    result = command(argv, environment, timeout=timeout)
    if result.exit_code:
        raise AcceptanceError(
            f"control command {Path(argv[0]).name} failed with exit {result.exit_code}: "
            + (result.stderr or result.output).decode("utf-8", "replace")[-1500:]
        )
    return result.output
