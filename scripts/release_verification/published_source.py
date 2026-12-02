"""Tagged-source observations from GitHub for published-consumer verification."""

from __future__ import annotations

import re
from time import monotonic, sleep

from scripts.acceptance.evidence.source import CommandExitError
from scripts.acceptance.evidence.source import MAX_OUTPUT
from scripts.acceptance.evidence.source import VerificationError
from scripts.acceptance.evidence.source import revision
from scripts.release_verification.published_contract import SKILL_SOURCE_PREFIX
from scripts.release_verification.published_contract import SkillManifest
from scripts.release_verification.published_contract import parse_tree_listing
from scripts.release_verification.published_contract import skill_file
from scripts.release_verification.published_ports import ConsumerPorts


_TREE_FILTER = (
    '"truncated\\t" + (.truncated | tostring), '
    '(.tree[] | select(.path | startswith("' + SKILL_SOURCE_PREFIX + '")) '
    '| [.path, .type, .mode, .sha, ((.size // 0) | tostring)] | @tsv)'
)


_GH_HTTP_ERROR = re.compile(rb"gh: [\x20-\x7e]+ \(HTTP ([0-9]{3})\)(?:\r?\n)?")
_GH_HTTP_FALLBACK = re.compile(rb"gh: HTTP ([0-9]{3})(?:\r?\n)?")
_SERVER_ERRORS = frozenset({500, 502, 503, 504})
_KNOWN_HTTP_ERRORS = _SERVER_ERRORS | {400, 401, 403, 404, 422, 429}
_SOURCE_READ_SECONDS = 60
_SOURCE_READ_ATTEMPTS = 3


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


def fetch_skill_manifest(
        ports: ConsumerPorts, receipt: dict, repo: str, commit: str,
        env: dict[str, str]) -> SkillManifest:
    """Derive the skill file set from the tagged commit and prove every blob's git hash."""
    commit = revision(commit, "skill-manifest")
    listing = _source_read(ports, receipt, "github-skill-tree", [
        "gh", "api", f"repos/{repo}/git/trees/{commit}?recursive=1", "--jq", _TREE_FILTER,
    ], env)
    entries = parse_tree_listing(listing)
    files = []
    for index, entry in enumerate(entries):
        if entry.size > MAX_OUTPUT:
            raise VerificationError("skill_file_too_large", "skill-manifest")
        content = _source_read(ports, receipt, f"github-skill-blob-{index}", [
            "gh", "api", "--header", "Accept: application/vnd.github.raw+json",
            f"repos/{repo}/git/blobs/{entry.blob_sha}",
        ], env)
        files.append(skill_file(entry, content))
    return SkillManifest(commit=commit, files=tuple(files))


def github_latest_tag(
        ports: ConsumerPorts, receipt: dict, repo: str, env: dict[str, str]) -> str:
    raw = ports.run(receipt, "github-latest-release", [
        "gh", "api", f"repos/{repo}/releases/latest", "--jq", ".tag_name",
    ], env, capture=True, timeout=30)
    try:
        value = raw.decode("ascii").strip()
    except UnicodeError:
        raise VerificationError("github_latest_invalid", "github-latest") from None
    if not value.startswith("v") or len(value) > 32:
        raise VerificationError("github_latest_invalid", "github-latest")
    return value
