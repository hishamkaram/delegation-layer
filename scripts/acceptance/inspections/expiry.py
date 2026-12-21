"""Validate queued and running expiration against durable inspection records."""

from __future__ import annotations

from pathlib import Path
from scripts.acceptance.evidence.validation import AcceptanceFailure
from scripts.acceptance.evidence.validation import require
from scripts.acceptance.evidence.files import digest
from scripts.acceptance.evidence.files import read_json


def _read_record(path: Path, description: str) -> dict[str, object]:
    require(path.is_file() and not path.is_symlink(), description + " is not a regular record")
    value = read_json(path)
    if not (isinstance(value, dict)):
        raise AcceptanceFailure(description + " is not an object")
    return value


def _require_absent(path: Path, description: str) -> None:
    require(not path.exists() and not path.is_symlink(), description + " unexpectedly exists")


def validate_expired_inspection(state: Path, task_id: str, row: dict[str, object],
                                started: bool) -> None:
    """Validate deadline evidence without inventing worker stop acknowledgments.

    Queued expiry is represented by the immutable request/receipt and the
    dispatcher deadline error; the worker returns before its start guard and
    therefore has no result or stop records.  A running worker must persist
    the stop request.  Reply and ended-state records are independently checked
    when the self-stop path manages to persist them, but their absence remains
    an unknown supervisor reply rather than fabricated acknowledgment.
    """
    directory = state / "inspections" / task_id
    request_path = directory / "request.json"
    request = _read_record(request_path, "inspection request")
    request_digest = digest(request_path)
    require(request.get("schema_version") == 1 and request.get("task_id") == task_id,
            "inspection request identity is invalid")
    deadline = request.get("deadline")
    if not (isinstance(deadline, str) and deadline):
        raise AcceptanceFailure("inspection request deadline is absent")

    receipt_path = directory / "receipt.json"
    receipt = _read_record(receipt_path, "inspection receipt")
    numeric = row.get("id")
    if not (isinstance(numeric, int) and not isinstance(numeric, bool) and numeric >= 0):
        raise AcceptanceFailure("expired inspection row has no numeric identity")
    require(receipt.get("schema_version") == 1 and
            receipt.get("request_sha256") == request_digest and
            receipt.get("numeric_task_id") == numeric,
            "inspection receipt does not bind the expired worker")

    start_path = directory / "start.json"
    if started:
        start = _read_record(start_path, "inspection start")
        require(start.get("schema_version") == 1 and
                start.get("request_sha256") == request_digest,
                "inspection start does not bind the expired request")
    else:
        _require_absent(start_path, "queued inspection start record")

    _validate_expired_inspection_result(directory, request_digest, started)
    _validate_expired_inspection_stop(directory, request, request_digest, numeric, deadline, started)


def _validate_expired_inspection_result(directory: Path, request_digest: str, started: bool) -> None:
    result_path = directory / "result.json"
    completion_path = directory / "completion.json"
    result_present = result_path.exists() or result_path.is_symlink()
    completion_present = completion_path.exists() or completion_path.is_symlink()
    if started:
        if result_present:
            result = _read_record(result_path, "inspection result")
            require(result.get("schema_version") == 1 and
                    result.get("request_sha256") == request_digest and
                    result.get("reason") == "deadline-expired" and
                    result.get("facts") == {},
                    "running expiry result is not an empty deadline result")
            require(completion_present, "running expiry result has no completion record")
            completion = _read_record(completion_path, "inspection completion")
            require(completion.get("schema_version") == 1 and
                    completion.get("request_sha256") == request_digest and
                    completion.get("result_sha256") == digest(result_path) and
                    completion.get("native_exit") == "unavailable",
                    "running expiry completion is not bound to unavailable work")
        else:
            require(not completion_present, "running expiry completion has no result")
    else:
        _require_absent(result_path, "queued inspection result")
        _require_absent(completion_path, "queued inspection completion")


def _validate_expired_inspection_stop(directory: Path, request: dict[str, object],
                                      request_digest: str, numeric: int, deadline: str,
                                      started: bool) -> None:
    stop_request_path = directory / "stop-request.json"
    stop_reply_path = directory / "stop-reply.json"
    stop_observation_path = directory / "stop-observation.json"
    if not started:
        for path, description in ((stop_request_path, "queued stop request"),
                                  (stop_reply_path, "queued stop reply"),
                                  (stop_observation_path, "queued stop observation")):
            _require_absent(path, description)
        return

    stop_request = _read_record(stop_request_path, "inspection stop request")
    binding = request.get("binding")
    if not (isinstance(binding, dict) and isinstance(binding.get("supervisor"), dict)):
        raise AcceptanceFailure("inspection request supervisor binding is absent")
    require(stop_request.get("schema_version") == 1 and
            stop_request.get("request_sha256") == request_digest and
            stop_request.get("numeric_task_id") == numeric and
            stop_request.get("deadline") == deadline and
            stop_request.get("supervisor") == binding["supervisor"],
            "inspection stop request is not the exact expired target")
    stop_digest = digest(stop_request_path)

    if stop_reply_path.exists() or stop_reply_path.is_symlink():
        reply = _read_record(stop_reply_path, "inspection stop reply")
        acknowledged = reply.get("acknowledged")
        if not (reply.get("schema_version") == 1 and
                reply.get("stop_sha256") == stop_digest and
                reply.get("numeric_task_id") == numeric and
                reply.get("action") == "kill" and
                isinstance(acknowledged, bool)):
            raise AcceptanceFailure("inspection stop reply is not an exact bounded kill result")
    if stop_observation_path.exists() or stop_observation_path.is_symlink():
        observation = _read_record(stop_observation_path, "inspection stop observation")
        require(observation.get("schema_version") == 1 and
                observation.get("stop_sha256") == stop_digest and
                observation.get("numeric_task_id") == numeric and
                observation.get("state") == "ended",
                "inspection stop observation is not an exact ended target")
