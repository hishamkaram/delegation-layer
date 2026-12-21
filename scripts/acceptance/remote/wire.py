"""Encode owner-only records and validate remote response envelopes."""

from __future__ import annotations
from pathlib import Path
import json
from scripts.acceptance.remote.errors import AcceptanceError


def object_value(value: object, label: str) -> dict[str, object]:
    if not isinstance(value, dict) or any(not isinstance(key, str) for key in value):
        raise AcceptanceError(f"{label} must be a JSON object")
    return value


def decode_object(data: bytes, label: str) -> dict[str, object]:
    return object_value(json.loads(data), label)


def remote_envelope(response: dict[str, object]) -> dict[str, object]:
    remote = object_value(response.get("remote"), "remote response")
    if remote.get("response") is None:
        raise AcceptanceError(
            "destination observation unavailable: "
            + json.dumps(remote.get("failure") or response.get("error"), sort_keys=True)
        )
    return object_value(remote.get("response"), "destination response")


def write_json(path: Path, value: object) -> None:
    path.write_text(json.dumps(value, sort_keys=True, separators=(",", ":")) + "\n")
    path.chmod(0o600)
