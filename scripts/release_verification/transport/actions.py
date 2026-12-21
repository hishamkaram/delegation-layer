"""Read the bounded complete list of artifacts for one Actions run."""

from __future__ import annotations

from typing import Protocol

from scripts.release_verification.transport.refusal import _refuse


class ArtifactClient(Protocol):
    """The listing consumes bounded JSON; transport ownership stays with its caller."""

    def json(self, endpoint: str, *, limit: int) -> object: ...


PAGE_SIZE = 100
MAX_PAGES = 10
LISTING_INVALID = "artifact_listing_invalid"
LISTING_INCOMPLETE = "artifact_listing_incomplete"


def _record(value: object) -> dict[str, object]:
    if not isinstance(value, dict) or any(not isinstance(key, str) for key in value):
        raise _refuse(LISTING_INVALID)
    return value


def list_run_artifacts(client: ArtifactClient, repository: str, run_id: int, *,
                       reply_limit: int) -> list[dict[str, object]]:
    """Every artifact row of the run; an inconsistent, duplicated or unfinished listing refuses."""
    rows: list[dict[str, object]] = []
    seen: set[int] = set()
    total: int | None = None
    for page in range(1, MAX_PAGES + 1):
        reply = _record(client.json(f"repos/{repository}/actions/runs/{run_id}/artifacts"
                                    f"?per_page={PAGE_SIZE}&page={page}", limit=reply_limit))
        count, listed = reply.get("total_count"), reply.get("artifacts")
        if (type(count) is not int or not 0 <= count <= PAGE_SIZE * MAX_PAGES
                or not isinstance(listed, list) or len(listed) > PAGE_SIZE
                or total is not None and count != total):
            raise _refuse(LISTING_INVALID)
        total = count
        for value in listed:
            row = _record(value)
            identity = row.get("id")
            if type(identity) is not int or identity <= 0 or identity in seen:
                raise _refuse(LISTING_INVALID)
            seen.add(identity)
            rows.append(row)
        if len(seen) == total:
            return rows
        if len(listed) < PAGE_SIZE or len(seen) > total:
            raise _refuse(LISTING_INCOMPLETE)
    raise _refuse(LISTING_INCOMPLETE)
