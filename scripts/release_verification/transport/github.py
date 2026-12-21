"""Own GitHub child invocations, their receipt records and streamed archive writes."""

from __future__ import annotations

import builtins
import errno
import hashlib
import os
import re
from dataclasses import dataclass
from pathlib import Path

from scripts.acceptance.processes.control.contracts import BoundedCommandError
from scripts.acceptance.processes.control.contracts import BoundedCommandResult
from scripts.acceptance.processes.control.contracts import CommandFailure
from scripts.acceptance.processes.control.contracts import OutputSink
from scripts.acceptance.processes.control.run import run_bounded_command
from scripts.acceptance.evidence.source import MAX_OUTPUT
from scripts.acceptance.evidence.source import REVISION_RE
from scripts.acceptance.evidence.source import VerificationError
from scripts.release_verification.filesystem import create_new_file
from scripts.acceptance.evidence.byteio import write_all
from scripts.release_verification.filesystem import write_new_file
from scripts.release_verification.transport.pages import RELEASES_STAGE, iter_releases
from scripts.release_verification.transport.payload import _encode_body, _json_response
from scripts.release_verification.transport.request import _api_argv, _require_endpoint
from scripts.release_verification.transport.values import object_value, positive_id


REQUEST_TIMEOUT = 120
DOWNLOAD_TIMEOUT = 600


# Neither segment may be a dot path that would leave the repository's endpoint.
_REPO_RE = re.compile(r"^(?!\.{1,2}/)[A-Za-z0-9_.-]{1,100}/(?!\.{1,2}$)[A-Za-z0-9_.-]{1,100}$")
# Local-file header, or the end-of-central-directory record of an empty archive.
_ZIP_SIGNATURES = (b"PK\x03\x04", b"PK\x05\x06")


@dataclass(frozen=True)
class ArtifactDownload:
    """A complete download: ``size`` bytes at ``path`` hash to ``sha256``."""

    path: Path
    size: int
    sha256: str


class _ArchiveWriter:
    """Own one new file and its running digest; the first refusal is kept in ``failure``.

    The bounded command owner delivers chunks here and never retains them.
    """

    def __init__(self, descriptor: int):
        self.descriptor = descriptor
        self.digest = hashlib.sha256()
        self.size = 0
        self.failure: str | None = None
        self._prefix = b""

    def __call__(self, chunk: bytes) -> None:
        if len(self._prefix) < 4:
            self._prefix += chunk[:4 - len(self._prefix)]
            if len(self._prefix) == 4 and self._prefix not in _ZIP_SIGNATURES:
                self.failure = "github_artifact_header_invalid"
                raise OSError("artifact header invalid")
        try:
            write_all(self.descriptor, chunk)
        except OSError:
            self.failure = "github_download_write_failed"
            raise
        self.digest.update(chunk)
        self.size += len(chunk)

    def finish(self) -> None:
        """Require a recognized header and a durable file of exactly the streamed size."""
        if len(self._prefix) < 4:
            raise VerificationError("github_artifact_header_invalid", "github-api")
        try:
            os.fsync(self.descriptor)
            stored = os.fstat(self.descriptor).st_size
        except OSError:
            raise VerificationError("github_download_write_failed", "github-api") from None
        if stored != self.size:
            raise VerificationError("github_download_write_failed", "github-api")


class GitHubClient:
    def __init__(self, receipt: dict, environment: dict[str, str]):
        self.receipt = receipt
        self.environment = environment

    def _begin(self, endpoint: str, method: str) -> dict[str, object]:
        """Validate the endpoint and append this request's single receipt record."""
        _require_endpoint(endpoint)
        commands = self.receipt.get("commands")
        if not isinstance(commands, list):
            raise VerificationError("receipt_commands_invalid", "github-api")
        record: dict[str, object] = {"name": "github-api", "endpoint": endpoint,
                                     "method": method, "exit_code": None}
        commands.append(record)
        return record

    def _execute(self, argv: list[str], record: dict[str, object], *, limit: int,
                 timeout: float, sink: OutputSink | None = None) -> BoundedCommandResult:
        """Run through the canonical owner; its typed failure and exit-code fact pass through."""
        try:
            result = run_bounded_command(
                argv, self.environment, max_output=limit, capture=True, timeout=timeout,
                sink=sink,
            )
        except BoundedCommandError as error:
            record["exit_code"] = error.exit_code
            raise
        record["exit_code"] = result.exit_code
        return result

    def _run(self, argv: list[str], record: dict[str, object], *, limit: int,
             timeout: float) -> builtins.bytes:
        try:
            result = self._execute(argv, record, limit=limit, timeout=timeout)
        except BoundedCommandError as error:
            raise VerificationError(error.reason.value, "github-api") from error
        if result.exit_code != 0:
            raise VerificationError("github_request_failed", "github-api")
        return result.output

    def _request(self, endpoint: str, *, method: str, accept: str,
                 fields: dict[str, str] | None, limit: int) -> builtins.bytes:
        record = self._begin(endpoint, method)
        argv = _api_argv(endpoint, method, accept)
        for name, value in (fields or {}).items():
            argv.extend(["-f", f"{name}={value}"])
        return self._run(argv, record, limit=limit, timeout=REQUEST_TIMEOUT)

    def json(self, endpoint: str, *, method: str = "GET",
             fields: dict[str, str] | None = None,
             limit: int = MAX_OUTPUT) -> dict[str, object] | list[object]:
        raw = self._request(endpoint, method=method, accept="application/vnd.github+json",
                            fields=fields, limit=limit)
        return _json_response(raw)

    def json_body(self, endpoint: str, body: dict[str, object], *, method: str,
                  body_path: Path, limit: int = MAX_OUTPUT) -> dict[str, object] | list[object]:
        """Send a nested JSON object as the request body and return the JSON reply.

        ``body_path`` must name a file that does not exist yet in a caller-owned
        directory; it is created owner-only, holds the exact encoded body, and is
        left for that owner to retain or remove. Fields are deliberately absent:
        with an input file ``gh`` would turn them into query parameters.
        """
        if method not in {"POST", "PUT", "PATCH"}:
            raise VerificationError("github_request_method_invalid", "github-api")
        data = _encode_body(body)
        record = self._begin(endpoint, method)
        record.update({"body_bytes": len(data), "body_sha256": hashlib.sha256(data).hexdigest()})
        write_new_file(body_path, data, path_code="github_request_body_path_invalid",
                       write_code="github_request_body_write_failed", stage="github-api")
        argv = _api_argv(endpoint, method, "application/vnd.github+json")
        argv.extend(["-H", "Content-Type: application/json", "--input", str(body_path)])
        return _json_response(self._run(argv, record, limit=limit, timeout=REQUEST_TIMEOUT))

    def bytes(self, endpoint: str, *, limit: int) -> builtins.bytes:
        return self._request(endpoint, method="GET", accept="application/octet-stream",
                             fields=None, limit=limit)

    def artifact_archive(self, repo: str, artifact_id: int, *, limit: int) -> builtins.bytes:
        # Actions archive redirects require the GitHub API media type, unlike release assets.
        return self._request(f"repos/{repo}/actions/artifacts/{artifact_id}/zip",
                             method="GET", accept="application/vnd.github+json",
                             fields=None, limit=limit)

    def raw_blob(self, repo: str, blob_sha: str, *, limit: int) -> builtins.bytes:
        """Return the exact bytes of one Git blob; the caller decides whether they hash to ``blob_sha``.

        The blob endpoint answers raw content only to its raw media type and refuses
        the generic octet-stream one, so the media type is fixed here.
        """
        if (_REPO_RE.fullmatch(repo) is None or type(blob_sha) is not str or len(blob_sha) != 40
                or REVISION_RE.fullmatch(blob_sha) is None or type(limit) is not int or limit <= 0):
            raise VerificationError("github_raw_blob_invalid", "github-api")
        return self._request(f"repos/{repo}/git/blobs/{blob_sha}", method="GET",
                             accept="application/vnd.github.raw+json", fields=None, limit=limit)

    def download_artifact(self, repo: str, artifact_id: int, destination: Path, *,
                          limit: int, timeout: float = DOWNLOAD_TIMEOUT) -> ArtifactDownload:
        """Stream one Actions artifact archive into a new file and hash it as it arrives.

        ``destination`` must not exist; it is created owner-only in a caller-owned
        directory. Any failure raises and leaves whatever arrived at ``destination``
        as partial evidence, never as a result: the caller owns its retention.
        The receipt record keeps ``bytes`` (the stored file size, read from the file),
        ``writer_failure`` (the writer's own refusal, if any), ``close_failed``, and
        ``sha256`` only after the file was fully written and closed.
        A refusal by the writer is reported under its own code only when the child's
        Wait is proven; otherwise the canonical closure failure code is kept and the
        writer's refusal stays in the receipt and the exception chain.
        """
        if (_REPO_RE.fullmatch(repo) is None or type(limit) is not int or limit <= 0):
            raise VerificationError("github_download_invalid", "github-api")
        positive_id(artifact_id, "github-api")
        endpoint = f"repos/{repo}/actions/artifacts/{artifact_id}/zip"
        record = self._begin(endpoint, "GET")
        record.update({"limit": limit, "bytes": 0, "sha256": None,
                       "writer_failure": None, "close_failed": False})
        descriptor = create_new_file(destination, "github_download_destination_invalid", stage="github-api")
        writer = _ArchiveWriter(descriptor)
        failure: BaseException | None = None
        try:
            self._stream_archive(endpoint, record, writer, limit=limit, timeout=timeout)
        except BaseException as error:
            failure = error
            raise
        finally:
            _close_download(record, writer, failure)
        digest = writer.digest.hexdigest()
        record["sha256"] = digest
        return ArtifactDownload(destination, writer.size, digest)

    def _stream_archive(self, endpoint: str, record: dict[str, object], writer: _ArchiveWriter,
                        *, limit: int, timeout: float) -> None:
        argv = _api_argv(endpoint, "GET", "application/vnd.github+json")
        try:
            result = self._execute(argv, record, limit=limit, timeout=timeout, sink=writer)
        except BoundedCommandError as error:
            raise _download_failure(error, writer) from error
        if result.exit_code != 0:
            raise VerificationError("github_request_failed", "github-api")
        writer.finish()

    def release(self, repo: str, tag: str) -> dict[str, object]:
        """Find one exact release, including drafts visible to this caller.

        GitHub's release-by-tag endpoint returns published releases only.
        Complete the bounded listing before accepting an unambiguous match.
        """
        found: dict[str, object] | None = None
        for value in iter_releases(self, repo):
            row = object_value(value, RELEASES_STAGE)
            if row.get("tag_name") == tag:
                positive_id(row.get("id"), RELEASES_STAGE)
                if found is not None:
                    raise VerificationError("github_release_ambiguous", RELEASES_STAGE)
                found = row
        if found is None:
            raise VerificationError("github_release_not_found", RELEASES_STAGE)
        return found


def _download_failure(error: BoundedCommandError, writer: _ArchiveWriter) -> VerificationError:
    """Name the writer's refusal only when the owner proved the child's Wait.

    ``exit_code`` is the owner's proof of closure. Without it (unknown Wait) the
    owner's own failure reason is the authoritative fact and is never rewritten.
    """
    if (error.reason is CommandFailure.CAPTURE_UNAVAILABLE and error.exit_code is not None
            and writer.failure is not None):
        return VerificationError(writer.failure, "github-api")
    return VerificationError(error.reason.value, "github-api")


def _close_download(record: dict[str, object], writer: _ArchiveWriter,
                    failure: BaseException | None) -> None:
    """Record the stored size, then close; a close fault never replaces a primary failure."""
    record["writer_failure"] = writer.failure
    try:
        record["bytes"] = os.fstat(writer.descriptor).st_size
    except OSError:
        record["bytes"] = None
    try:
        os.close(writer.descriptor)
    except OSError as close_error:
        record["close_failed"] = True
        if failure is None:
            raise VerificationError("github_download_close_failed", "github-api") from close_error
        failure.add_note("download file close failed: " + errno.errorcode.get(
            close_error.errno or 0, "unknown"))
