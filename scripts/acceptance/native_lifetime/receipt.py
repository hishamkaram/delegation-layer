"""Read the native proof writer's bounded UTF-8 JSON before validating its claims."""

import json
from pathlib import Path
from typing import Never

from scripts.acceptance.evidence.bounded_files import BoundedReadError, ReadFailure, read_bounded_regular_file


MAX_RECEIPT_BYTES = 16 * 1024
_INVALID_SIZE = "native lifetime receipt is empty or exceeds its byte limit"


def _unique_object(pairs: list[tuple[str, object]]) -> dict[str, object]:
    result: dict[str, object] = {}
    for key, value in pairs:
        if key in result:
            raise ValueError("duplicate JSON field")
        result[key] = value
    return result


def _reject_constant(_value: str) -> Never:
    raise ValueError("nonstandard JSON constant")


def read_receipt(path: Path) -> tuple[object | None, list[str]]:
    try:
        content = read_bounded_regular_file(path, MAX_RECEIPT_BYTES)
    except BoundedReadError as error:
        if error.reason is ReadFailure.INVALID:
            return None, ["native lifetime receipt is not a regular file"]
        if error.reason is ReadFailure.TOO_LARGE:
            return None, [_INVALID_SIZE]
        if error.reason is ReadFailure.CHANGED:
            return None, ["native lifetime receipt changed while opening"]
        return None, ["native lifetime receipt is missing or unreadable"]
    if not content:
        return None, [_INVALID_SIZE]
    try:
        return json.loads(content.decode("utf-8"), object_pairs_hook=_unique_object,
                          parse_constant=_reject_constant), []
    except (ValueError, RecursionError):
        return None, ["native lifetime receipt is not valid UTF-8 JSON"]
