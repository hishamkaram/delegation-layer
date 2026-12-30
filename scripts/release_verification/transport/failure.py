"""Classify complete GitHub CLI failure diagnostics for idempotent reads."""

from __future__ import annotations

from dataclasses import dataclass
import re


READ_ATTEMPTS = 3

_HTTP_ERROR = re.compile(rb"gh: [\x20-\x7e]+ \(HTTP ([0-9]{3})\)(?:\r?\n)?")
_HTTP_FALLBACK = re.compile(rb"gh: HTTP ([0-9]{3})(?:\r?\n)?")
# Every gh command except `gh api` prints the answer's URL instead.
_HTTP_COMMAND = re.compile(rb"HTTP ([0-9]{3})(?:: [\x20-\x7e]+)? \(https://[^\s()]+\)(?:\r?\n)?")
_SERVER_ERRORS = frozenset({500, 502, 503, 504})
_KNOWN_HTTP_ERRORS = _SERVER_ERRORS | {400, 401, 403, 404, 422, 429}

# gh prints Go's own transport error when a request ends without a complete reply. `EOF`, `unexpected EOF`,
# a reset, a refusal and a proxy's `Service Unavailable` were observed from gh 2.108.0; the others are the
# messages of Go's net, net/http and net/http/internal/http2. Every form is listed on purpose: gh prints a
# refused certificate, a redirect loop, a malformed header or a proxy's 4xx refusal in the same place.
_CUT_REPLY = (rb"(?:unexpected EOF|(?:read|write) tcp [^\s]+->[^\s]+: (?:read|write): [a-z ]+"
              rb"|stream error: stream ID [0-9]+; [A-Z0-9_]+(?:; [\x20-\x7e]+)?"
              rb"|http2: (?:client connection lost|server sent GOAWAY and closed the connection; [\x20-\x7e]+))")
# `gh release download` also looks the release up with a GraphQL query, which GitHub accepts only as a POST.
_NO_REPLY = (rb'(?:Get "https://[^"\s]+"|Post "https://api\.github\.com/graphql"): (?:' + _CUT_REPLY +
             rb"|EOF|(?:proxyconnect tcp: )?dial tcp[: ][\x20-\x7e]+|net/http: TLS handshake timeout"
             rb"|http: server closed idle connection|Bad Gateway|Service Unavailable|Gateway Timeout)")
_NO_HOST = (rb"error connecting to [A-Za-z0-9.-]+\r?\n"
            rb"check your internet connection or https://githubstatus\.com")
_INTERRUPTED = re.compile(rb"(?:" + rb"|".join((_CUT_REPLY, _NO_REPLY, _NO_HOST)) + rb")\r?\n?")


@dataclass(frozen=True)
class ReadFailure:
    """A safe category and status; private message bytes never enter a receipt or error text."""

    category: str
    http_status: int | None = None

    @property
    def transient(self) -> bool:
        return self.category in ("server_error", "connection_error")


_UNRECOGNIZED = ReadFailure("unrecognized_failure")


def read_failure(exit_code: int, stderr: bytes) -> ReadFailure:
    """Only a complete, known gh diagnostic can make a failed read transient."""
    if exit_code <= 0:
        return _UNRECOGNIZED
    if _INTERRUPTED.fullmatch(stderr):
        return ReadFailure("connection_error")
    match = _HTTP_FALLBACK.fullmatch(stderr) or _HTTP_COMMAND.fullmatch(stderr)
    if match is None:
        if stderr.count(b"(HTTP ") != 1:
            return _UNRECOGNIZED
        match = _HTTP_ERROR.fullmatch(stderr)
    if match is None or (status := int(match[1])) not in _KNOWN_HTTP_ERRORS:
        return _UNRECOGNIZED
    lower = stderr.lower()
    if status == 429 or b"rate limit" in lower or b"retry-after" in lower:
        return ReadFailure("rate_limit", status)
    return ReadFailure("server_error" if status in _SERVER_ERRORS else "permanent_http_error", status)


def retry_delay(failure: ReadFailure, attempt: int, remaining: float) -> int | None:
    """Seconds to wait before the next read, or None when this failure is the read's result."""
    if failure.transient and attempt < READ_ATTEMPTS and remaining > attempt:
        return attempt
    return None
