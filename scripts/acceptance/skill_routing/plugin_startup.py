"""A bounded loopback archive fixture for real native first-fetch acceptance.

The existing Processes owner starts and joins the server. This module owns only
its borrowed stdin's EOF and the archive/HTTP observations, never provider tasks.
"""

from __future__ import annotations

import argparse
from collections.abc import Mapping
import hashlib
from http.server import BaseHTTPRequestHandler, HTTPServer
import json
import math
import os
from pathlib import Path
import re
import selectors
from socketserver import TCPServer
import sys
import time
import uuid
import zipfile

from scripts.acceptance.processes.contracts import BorrowedInput
from scripts.acceptance.processes.operations import Process
from scripts.acceptance.evidence.bounded_files import BoundedReadError
from scripts.acceptance.evidence.bounded_files import read_bounded_regular_file

MAX_ARCHIVE_BYTES = 8 * 1024 * 1024
MAX_FETCHES = 4
MAX_FETCH_RECORD_BYTES = 32768
ORIGIN_FILENAME = ".delegate-first-fetch-origin"


class _LoopbackHTTPServer(HTTPServer):
    """Keep numeric loopback binding independent of host-name resolution."""

    def server_bind(self) -> None:
        TCPServer.server_bind(self)
        host, port = self.server_address[:2]
        if not isinstance(host, str):
            raise TypeError("loopback server returned a non-text bound address")
        self.server_name = host
        self.server_port = port


def origin_bytes(origin: str) -> bytes:
    """The fixture owns this data-only nonce; it changes no plugin component."""
    if re.fullmatch(r"[0-9a-f]{32}", origin) is None:
        raise ValueError("first-fetch archive origin is invalid")
    return (origin + "\n").encode("ascii")


def _write_json(path: Path, value: object) -> None:
    temporary = path.with_suffix(".tmp")
    temporary.write_text(json.dumps(value) + "\n", encoding="utf-8")
    temporary.replace(path)


def build_archive(plugin: Path, destination: Path, *, origin: str) -> dict[str, object]:
    """Package reviewed plugin source, never installed executable selections."""
    marker = origin_bytes(origin)
    if not (plugin / ".claude-plugin/plugin.json").is_file():
        raise ValueError("first-fetch fixture requires a source plugin manifest")
    if (plugin / ORIGIN_FILENAME).exists() or (plugin / ORIGIN_FILENAME).is_symlink():
        raise ValueError("first-fetch source contains the reserved origin marker")
    with zipfile.ZipFile(destination, "x", compression=zipfile.ZIP_DEFLATED) as archive:
        source_bytes = len(marker)
        for path in sorted(plugin.rglob("*")):
            if path.is_symlink():
                raise ValueError("first-fetch source plugin contains a symlink")
            if path.is_file():
                source_bytes += path.stat().st_size
                if source_bytes > MAX_ARCHIVE_BYTES:
                    raise ValueError("first-fetch plugin source exceeds the fixture bound")
                archive.write(path, path.relative_to(plugin).as_posix())
        archive.writestr(ORIGIN_FILENAME, marker)
    data = destination.read_bytes()
    if not data or len(data) > MAX_ARCHIVE_BYTES:
        raise ValueError("first-fetch plugin archive exceeds the fixture bound")
    return {"length": len(data), "sha256": hashlib.sha256(data).hexdigest()}


class FetchFixture:
    """Own one EOF writer until the registered HTTP child has been joined."""

    def __init__(self, process: Process, writer: int, directory: Path,
                 url: str, archive: dict[str, object], origin: str):
        self.process = process
        self._writer: int | None = writer
        self.directory = directory
        self.url = url
        self.archive = archive
        self.origin = origin

    def close(self) -> None:
        if self._writer is not None:
            os.close(self._writer)
            self._writer = None
        self.process.wait(timeout=10)

    def observation(self, *, timeout: float = 0) -> dict[str, object]:
        if not math.isfinite(timeout) or not 0 <= timeout <= 10:
            raise ValueError("first-fetch receipt observation must be bounded by ten seconds")
        record = self.directory / "requests.jsonl"
        deadline = time.monotonic() + timeout
        while not record.exists() and time.monotonic() < deadline:
            if self.process.poll() is not None:
                break
            time.sleep(0.01)
        return verify_fetch(record, self.url, self.archive)


def start(owner, directory: Path, plugin: Path, *, lease_seconds: int) -> FetchFixture:
    """Use the existing process registry; EOF requests a bounded natural exit."""
    if not 1 <= lease_seconds <= 900:
        raise ValueError("first-fetch fixture lease must be between 1 and 900 seconds")
    archive_path = directory / "plugin.zip"
    origin = uuid.uuid4().hex
    archive = build_archive(plugin, archive_path, origin=origin)
    reader, writer = os.pipe()
    process = None
    fixture = None
    startup_error: BaseException | None = None
    try:
        process = owner.processes.start(
            "plugin-fetch-server",
            [sys.executable, "-m", __name__, "--serve", str(archive_path),
             "--directory", str(directory), "--nonce", uuid.uuid4().hex,
             "--lease-seconds", str(lease_seconds)],
            Path(__file__).resolve().parents[3], environment={},
            borrowed_input=BorrowedInput(input_fd=reader),
        )
        ready = directory / "ready.json"
        deadline = time.monotonic() + 10
        while not ready.is_file():
            if process.poll() is not None:
                raise RuntimeError("first-fetch server ended before readiness")
            if time.monotonic() >= deadline:
                raise TimeoutError("first-fetch server readiness expired")
            time.sleep(0.02)
        value = json.loads(ready.read_text(encoding="utf-8"))
        url = value.get("url") if isinstance(value, dict) else None
        if not isinstance(url, str) or re.fullmatch(
                r"http://127\.0\.0\.1:[1-9][0-9]*/[0-9a-f]{32}/plugin\.zip", url) is None:
            raise ValueError("first-fetch server returned an invalid owned URL")
        fixture = FetchFixture(process, writer, directory, url, archive, origin)
        return fixture
    except BaseException as error:
        startup_error = error
        raise
    finally:
        os.close(reader)
        if fixture is None:
            os.close(writer)
            if process is not None:
                try:
                    process.wait(timeout=10)
                except BaseException as cleanup_error:
                    if startup_error is None:
                        raise
                    startup_error.add_note("first-fetch helper cleanup remains unresolved: " + str(cleanup_error))


def read_fetch_record(record: Path) -> bytes:
    """Use the same pinned journal bound for verification and retained proof."""
    try:
        return read_bounded_regular_file(record, MAX_FETCH_RECORD_BYTES)
    except BoundedReadError as error:
        raise ValueError("completed first-fetch evidence is unavailable") from error


def verify_fetch(record: Path, url: str, archive: Mapping[str, object]) -> dict[str, object]:
    """Only a completed body delivery counts; readiness or a failed GET does not."""
    length, digest = archive.get("length"), archive.get("sha256")
    if (re.fullmatch(r"http://127\.0\.0\.1:[1-9][0-9]*/[0-9a-f]{32}/plugin\.zip", url) is None
            or type(length) is not int or not 1 <= length <= MAX_ARCHIVE_BYTES
            or not isinstance(digest, str) or re.fullmatch(r"[0-9a-f]{64}", digest) is None):
        raise ValueError("first-fetch archive controls are invalid")
    observations = [json.loads(line) for line in read_fetch_record(record).decode("utf-8").splitlines()]
    if not observations or len(observations) > MAX_FETCHES:
        raise ValueError("first-fetch request inventory is invalid")
    for row in observations:
        if not isinstance(row, dict) or row != {
                "url": url, "method": "GET", "completed": True,
                "length": archive["length"], "sha256": archive["sha256"]}:
            raise ValueError("first-fetch evidence does not bind the completed candidate archive")
    # This is server-side body delivery, not proof the native client loaded it.
    return {"status": "served", "request_count": len(observations), **archive}


def serve(archive: Path, directory: Path, nonce: str, lease_seconds: int) -> int:
    if re.fullmatch(r"[0-9a-f]{32}", nonce) is None or not 1 <= lease_seconds <= 900:
        raise ValueError("invalid first-fetch server controls")
    if not archive.is_file() or archive.is_symlink():
        raise ValueError("first-fetch archive is not an owned regular file")
    if not 1 <= archive.stat().st_size <= MAX_ARCHIVE_BYTES:
        raise ValueError("first-fetch archive exceeds its bound")
    data = archive.read_bytes()
    if not data or len(data) > MAX_ARCHIVE_BYTES:
        raise ValueError("first-fetch archive changed beyond its bound")
    digest = hashlib.sha256(data).hexdigest()
    path = "/" + nonce + "/plugin.zip"
    url = ""
    requests = 0
    observations: list[dict[str, object]] = []

    class Handler(BaseHTTPRequestHandler):
        def setup(self) -> None:
            self.request.settimeout(3)
            super().setup()

        def do_GET(self):
            nonlocal requests
            requests += 1
            if self.path != path or requests > MAX_FETCHES:
                self.send_error(404)
                return
            self.send_response(200)
            self.send_header("Content-Type", "application/zip")
            self.send_header("Content-Length", str(len(data)))
            self.end_headers()
            self.wfile.write(data)
            self.wfile.flush()
            observations.append({"url": url, "method": "GET", "completed": True,
                                 "length": len(data), "sha256": digest})
            record = directory / "requests.jsonl"
            temporary = record.with_suffix(".tmp")
            temporary.write_text("".join(json.dumps(row) + "\n" for row in observations), encoding="utf-8")
            temporary.replace(record)

        def log_message(self, format: str, *args: object) -> None:
            # Requests contain no credentials, and unrelated HTTP detail is not evidence.
            return

    with _LoopbackHTTPServer(("127.0.0.1", 0), Handler) as server, selectors.DefaultSelector() as selector:
        url = f"http://127.0.0.1:{server.server_port}" + path
        _write_json(directory / "ready.json", {"url": url})
        selector.register(server, selectors.EVENT_READ)
        selector.register(sys.stdin, selectors.EVENT_READ)
        deadline = time.monotonic() + lease_seconds
        while time.monotonic() < deadline:
            for key, _mask in selector.select(timeout=min(0.2, max(0, deadline - time.monotonic()))):
                if key.fileobj is server:
                    server.handle_request()
                else:
                    return 0
    return 2


def main() -> int:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--serve", type=Path, required=True)
    parser.add_argument("--directory", type=Path, required=True)
    parser.add_argument("--nonce", required=True)
    parser.add_argument("--lease-seconds", type=int, required=True)
    args = parser.parse_args()
    return serve(args.serve, args.directory, args.nonce, args.lease_seconds)


if __name__ == "__main__":
    raise SystemExit(main())
