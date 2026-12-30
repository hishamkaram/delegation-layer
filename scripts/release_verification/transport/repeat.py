"""Repeat one recorded, idempotent ``gh`` read inside the time that a single attempt already had."""

from __future__ import annotations

from time import monotonic, sleep

from scripts.acceptance.evidence.source import CommandExitError
from scripts.acceptance.evidence.source import VerificationError
from scripts.release_verification.ports import ConsumerRun
from scripts.release_verification.transport.failure import read_failure, retry_delay


def _command_name(name: str, attempt: object) -> str:
    return name if attempt == 1 else f"{name}-attempt-{attempt}"


def settled_attempts(receipt: dict) -> frozenset[str]:
    """Name the interrupted commands whose own read later succeeded; no other failure is settled."""
    rows = receipt.get("github_source_reads")
    settled: set[str] = set()
    interrupted: list[str] = []
    for row in rows if isinstance(rows, list) else []:
        if not isinstance(row, dict):
            return frozenset()
        name, attempt = str(row.get("stage")), row.get("attempt")
        if interrupted != [_command_name(name, number) for number in range(1, len(interrupted) + 1)] \
                or attempt != len(interrupted) + 1:
            return frozenset()
        if row.get("retry") is True:
            interrupted.append(_command_name(name, attempt))
            continue
        if row.get("category") == "command_succeeded":
            settled.update(interrupted)
        interrupted = []
    return frozenset(settled)


def repeatable_read(run: ConsumerRun, receipt: dict, name: str,
                    argv: list[str], env: dict[str, str], *, budget: float) -> bytes:
    """Return one read's output, with one total execution/backoff deadline of ``budget`` seconds.

    ``argv`` must only read GitHub and must be safe to start again from the beginning.
    This module owns only derived source-read facts. The canonical command
    owner retains every child's Start, capture, termination and exact Wait.
    """
    deadline = monotonic() + budget
    attempt = 1
    last_error: CommandExitError | None = None
    last_row: dict | None = None
    while True:
        remaining = deadline - monotonic()
        if remaining <= 0:
            if last_error is not None:
                if last_row is not None:
                    last_row["retry"] = False
                raise last_error
            raise VerificationError("command_timeout", name)
        rows = receipt.setdefault("github_source_reads", [])
        if not isinstance(rows, list):
            raise VerificationError("receipt_source_reads_invalid", name)
        row = {"stage": name, "attempt": attempt, "category": "command_pending",
               "http_status": None, "retry": False}
        rows.append(row)
        try:
            output = run(receipt, _command_name(name, attempt), argv, env, capture=True,
                         capture_stderr=True, timeout=remaining)
        except CommandExitError as error:
            failure = read_failure(error.exit_code, error.stderr)
            delay = retry_delay(failure, attempt, deadline - monotonic())
            row.update(category=failure.category, http_status=failure.http_status, retry=delay is not None)
            if delay is None:
                raise
            last_error, last_row = error, row
            try:
                sleep(delay)
            except BaseException:
                row["retry"] = False
                raise
            attempt += 1
        except Exception:
            row["category"] = "command_fault"
            raise
        else:
            row["category"] = "command_succeeded"
            return output
