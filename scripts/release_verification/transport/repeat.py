"""Repeat one recorded, idempotent ``gh`` read inside the time that a single attempt already had."""

from __future__ import annotations

from time import monotonic, sleep

from scripts.acceptance.evidence.source import CommandExitError
from scripts.acceptance.evidence.source import VerificationError
from scripts.release_verification.ports import ConsumerRun
from scripts.release_verification.transport.failure import read_failure, retry_delay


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
        stage = name if attempt == 1 else f"{name}-attempt-{attempt}"
        try:
            output = run(receipt, stage, argv, env, capture=True,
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
