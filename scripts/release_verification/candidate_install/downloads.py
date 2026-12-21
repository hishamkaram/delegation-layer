"""Bind installer requests to the candidate downloads served by the isolated shim."""

from __future__ import annotations

from dataclasses import dataclass
from pathlib import Path

from scripts.release_verification.candidate.inventory import CHECKSUMS_PATH
from scripts.acceptance.evidence.source import VerificationError
from scripts.release_verification.contract import expected_archive
from scripts.release_verification.candidate_install.contract import CandidateInstallRequest


REQUEST_SERVED = "served"


REQUEST_DENIED = "denied"


@dataclass(frozen=True)
class ReleaseUrls:
    """The only two URLs the installer may request for the intended tag."""

    archive: str
    checksums: str

    def expected(self) -> tuple[str, str]:
        return (self.archive, self.checksums)


@dataclass(frozen=True)
class RequestRecord:
    outcome: str
    url: str


def release_url_pair(repo: str, tag: str, archive: str) -> ReleaseUrls:
    base = f"https://github.com/{repo}/releases/download/{tag}/"
    return ReleaseUrls(base + archive, base + CHECKSUMS_PATH)


def release_urls(request: CandidateInstallRequest, info: dict[str, str]) -> ReleaseUrls:
    return release_url_pair(request.repo, request.tag, expected_archive(info, request.tag))


def url_served_files(request: CandidateInstallRequest, urls: ReleaseUrls) -> dict[str, Path]:
    """Exact URL to local file map; nothing else is ever answered."""
    if request.files.checksums is None:
        raise VerificationError("candidate_checksums_missing", "validate-candidate")
    return {urls.archive: request.files.archive, urls.checksums: request.files.checksums}


def parse_request_log(raw: bytes) -> tuple[RequestRecord, ...]:
    try:
        lines = raw.decode("utf-8").splitlines()
    except UnicodeError:
        raise VerificationError("candidate_request_log_invalid", "verify-requests") from None
    records = []
    for line in lines:
        outcome, separator, url = line.partition("\t")
        if (not separator or outcome not in {REQUEST_SERVED, REQUEST_DENIED}
                or not url or any(char.isspace() for char in url)):
            raise VerificationError("candidate_request_log_invalid", "verify-requests")
        records.append(RequestRecord(outcome, url))
    return tuple(records)


def reject_denied(records: tuple[RequestRecord, ...]) -> None:
    if any(record.outcome == REQUEST_DENIED for record in records):
        raise VerificationError("candidate_url_denied", "verify-requests")


def require_requests(records: tuple[RequestRecord, ...], urls: ReleaseUrls) -> None:
    """The installer downloaded exactly the archive then the checksums, with no refusal."""
    reject_denied(records)
    if records != tuple(RequestRecord(REQUEST_SERVED, url) for url in urls.expected()):
        raise VerificationError("candidate_requests_unexpected", "verify-requests")
