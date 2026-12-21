"""Bounded GitHub source reads with a per-read retry budget."""

from __future__ import annotations

from time import monotonic, sleep

from scripts.acceptance.evidence.source import CommandExitError
from scripts.acceptance.evidence.source import VerificationError
from scripts.release_verification.ports import ConsumerPorts
from scripts.release_verification.published.http import _http_failure


_SOURCE_READ_SECONDS = 60


_SOURCE_READ_ATTEMPTS = 3


def _source_read(ports: ConsumerPorts, receipt: dict, name: str,
                 argv: list[str], env: dict[str, str]) -> bytes:
    """Read one immutable tree/blob with one total execution/backoff deadline.

    This module owns only derived source-read facts. The canonical command
    owner retains every child's Start, capture, termination and exact Wait.
    """
    deadline = monotonic() + _SOURCE_READ_SECONDS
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
            output = ports.run(receipt, stage, argv, env, capture=True,
                               capture_stderr=True, timeout=remaining)
        except CommandExitError as error:
            category, status = _http_failure(error)
            row.update(category=category, http_status=status)
            retry = (category == "server_error" and attempt < _SOURCE_READ_ATTEMPTS
                     and deadline - monotonic() > attempt)
            row["retry"] = retry
            if not retry:
                raise
            last_error, last_row = error, row
            try:
                sleep(attempt)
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
