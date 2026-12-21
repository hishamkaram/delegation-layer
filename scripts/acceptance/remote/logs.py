"""Verify raw log ranges against live and sealed destination evidence."""

from __future__ import annotations
import base64
import hashlib
from scripts.acceptance.remote.errors import AcceptanceError
from scripts.acceptance.remote.session import Exercise
from scripts.acceptance.remote.wire import decode_object
from scripts.acceptance.remote.wire import object_value


def read_log_range(run: Exercise, handle: str, *args: str) -> tuple[bytes, dict[str, object]]:
    response = run.delegate("logs", handle, "--stream", "stdout", *args, record=False)
    logs = object_value(response.get("logs"), "log range response")
    chunk = object_value(logs.get("range"), "log range")
    encoded = logs.get("data_base64")
    if not isinstance(encoded, str):
        raise AcceptanceError("log range bytes are not encoded")
    data = base64.b64decode(encoded, validate=True)
    if chunk.get("length") != len(data) or len(data) > 65536:
        raise AcceptanceError("log range length is not bounded or differs from its bytes")
    if data and chunk.get("range_sha256") != hashlib.sha256(data).hexdigest():
        raise AcceptanceError("log range checksum differs from its bytes")
    return data, chunk


def verify_logs(run: Exercise, task: str, *, sealed: bool) -> tuple[int, str]:
    handle = "remote:" + task
    metadata = object_value(run.delegate("logs", handle).get("logs"), "log metadata")
    streams = metadata.get("streams")
    if not isinstance(streams, list):
        raise AcceptanceError("log metadata has no streams")
    stdout = next((object_value(stream, "stream") for stream in streams
                   if isinstance(stream, dict) and stream.get("stream") == "stdout"), None)
    if stdout is None or stdout.get("available") is not True or stdout.get("sealed") is not sealed:
        raise AcceptanceError("stdout metadata did not preserve availability and seal state")
    first, first_range = read_log_range(run, handle, "--offset", "0", "--limit", "19")
    if len(first) != 19 or first_range.get("offset") != 0:
        raise AcceptanceError("initial log range did not preserve the requested bound")
    cursor = first_range.get("cursor")
    if not isinstance(cursor, str) or not cursor:
        raise AcceptanceError("log range has no resumable cursor")
    rest, rest_range = read_log_range(run, handle, "--cursor", cursor, "--limit", "65536")
    if rest_range.get("offset") != len(first):
        raise AcceptanceError("log cursor did not resume after the previous range")
    if first_range.get("sealed") is not sealed or rest_range.get("sealed") is not sealed:
        raise AcceptanceError("log range seal state differs from the controlled fixture")
    combined = first + rest
    if sealed:
        expected = decode_object(run.inside(
            "python3", "-c",
            "from pathlib import Path;import hashlib,json,sys;"
            "b=(Path('/state/tasks')/sys.argv[1]/'raw/stdout').read_bytes();"
            "print(json.dumps({'length':len(b),'sha256':hashlib.sha256(b).hexdigest()}))",
            task), "owned raw log identity")
        if expected != {"length": len(combined), "sha256": hashlib.sha256(combined).hexdigest()}:
            raise AcceptanceError("remote log ranges differ from the owned destination bytes")
        if (stdout.get("size") != expected["length"]
                or stdout.get("sha256") != expected["sha256"]
                or first_range.get("whole_sha256") != expected["sha256"]
                or rest_range.get("whole_sha256") != expected["sha256"]):
            raise AcceptanceError("sealed log metadata differs from its retained evidence")
        if b"remote SSH snapshot" not in combined:
            raise AcceptanceError("sealed log does not belong to the requested fixture task")
        cursor = rest_range.get("cursor")
        if not isinstance(cursor, str) or not cursor:
            raise AcceptanceError("final log range has no cursor")
        eof, _ = read_log_range(run, handle, "--cursor", cursor, "--limit", "65536")
        if eof:
            raise AcceptanceError("sealed log cursor did not stop at EOF")
    elif not combined or stdout.get("sha256") or first_range.get("whole_sha256") or rest_range.get("whole_sha256"):
        raise AcceptanceError("live log was empty or claimed a whole-file checksum")
    identity = len(combined), hashlib.sha256(combined).hexdigest()
    run.record_scenario(
        "logs-sealed" if sealed else "logs-live",
        task_id=task, length=identity[0], range_sha256=identity[1],
    )
    return identity
