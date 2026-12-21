"""Classify complete GitHub CLI failure diagnostics for source retries."""

from __future__ import annotations

import re

from scripts.acceptance.evidence.source import CommandExitError


_GH_HTTP_ERROR = re.compile(rb"gh: [\x20-\x7e]+ \(HTTP ([0-9]{3})\)(?:\r?\n)?")


_GH_HTTP_FALLBACK = re.compile(rb"gh: HTTP ([0-9]{3})(?:\r?\n)?")


_SERVER_ERRORS = frozenset({500, 502, 503, 504})


_KNOWN_HTTP_ERRORS = _SERVER_ERRORS | {400, 401, 403, 404, 422, 429}


def _http_failure(error: CommandExitError) -> tuple[str, int | None]:
    """Only a complete normal GH diagnostic can authorize a server-error retry.

    The message form is grounded in gh's observed HTTP404 diagnostic. gh's
    processResponse also emits a bare status when it has no JSON message.
    Private message bytes never enter the receipt or error text.
    """
    if error.exit_code <= 0:
        return "unrecognized_failure", None
    match = _GH_HTTP_FALLBACK.fullmatch(error.stderr)
    if match is None:
        if error.stderr.count(b"(HTTP ") != 1:
            return "unrecognized_failure", None
        match = _GH_HTTP_ERROR.fullmatch(error.stderr)
    if match is None or (status := int(match[1])) not in _KNOWN_HTTP_ERRORS:
        return "unrecognized_failure", None
    lower = error.stderr.lower()
    if status == 429 or b"rate limit" in lower or b"retry-after" in lower:
        return "rate_limit", status
    return ("server_error" if status in _SERVER_ERRORS else "permanent_http_error"), status
