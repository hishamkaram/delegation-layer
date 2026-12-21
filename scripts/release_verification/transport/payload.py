"""Bound the JSON request envelope and decode response objects without coercion."""

from __future__ import annotations

import json

from scripts.acceptance.evidence.source import VerificationError


# Encoded request bodies live in memory. The cap is generous for a base64 Git blob
# (about 4/3 of its payload plus the JSON envelope) of the largest accepted proof.
MAX_REQUEST_BODY = 4 << 20


_MAX_BODY_DEPTH = 32


def _json_response(raw: bytes) -> dict[str, object] | list[object]:
    try:
        value = json.loads(raw)
    except (UnicodeError, ValueError, RecursionError) as error:
        raise VerificationError("github_response_invalid", "github-api") from error
    if not isinstance(value, (dict, list)):
        raise VerificationError("github_response_invalid", "github-api")
    return value


def _require_json_value(value: object, depth: int = 0) -> None:
    """Accept only exact JSON types with string object keys within a finite depth."""
    if depth > _MAX_BODY_DEPTH:
        raise ValueError("body nesting exceeds the bound")
    if type(value) in (type(None), bool, int, float, str):
        return
    if type(value) is list:
        for item in value:
            _require_json_value(item, depth + 1)
    elif type(value) is dict:
        for key, item in value.items():
            if type(key) is not str:
                raise ValueError("body object key is not a string")
            _require_json_value(item, depth + 1)
    else:
        raise TypeError("body value is not JSON")


def _encode_body(body: dict[str, object]) -> bytes:
    try:
        if type(body) is not dict:
            raise TypeError("body is not a JSON object")
        _require_json_value(body)
        data = json.dumps(body, allow_nan=False, sort_keys=True,
                          separators=(",", ":")).encode("ascii")
    except (TypeError, ValueError, RecursionError):
        raise VerificationError("github_request_body_invalid", "github-api") from None
    if len(data) > MAX_REQUEST_BODY:
        raise VerificationError("github_request_body_invalid", "github-api")
    return data
