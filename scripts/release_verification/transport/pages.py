"""Exhaust API listings and refuse malformed or incomplete release pages."""

from __future__ import annotations

from collections.abc import Iterator

from scripts.acceptance.evidence.source import VerificationError
from typing import Protocol


RELEASE_PAGE_SIZE = 30
MAX_RELEASE_PAGES = 100
MAX_RELEASE_PAGE_BYTES = 1 << 20
RELEASES_STAGE = "github-release"
ASSET_PAGE_SIZE = 100
MAX_ASSET_PAGES = 100
ASSETS_STAGE = "github-release-assets"


class ListingClient(Protocol):
    def json(self, endpoint: str, *, limit: int) -> object: ...


def iter_releases(client: ListingClient, repo: str) -> Iterator[object]:
    """Yield every listed release row, drafts included, one validated page at a time.

    This owns only page shape and exhaustion: a short page ends the listing, and a
    full final page leaves it incomplete. Callers own row policy and must consume
    the whole iterator before acting on what it lists.
    """
    for page in range(1, MAX_RELEASE_PAGES + 1):
        rows = client.json(f"repos/{repo}/releases?per_page={RELEASE_PAGE_SIZE}&page={page}",
                           limit=MAX_RELEASE_PAGE_BYTES)
        if not isinstance(rows, list) or len(rows) > RELEASE_PAGE_SIZE:
            raise VerificationError("github_releases_invalid", RELEASES_STAGE)
        yield from rows
        if len(rows) < RELEASE_PAGE_SIZE:
            return
    raise VerificationError("github_releases_pagination_incomplete", RELEASES_STAGE)


def iter_release_assets(client: ListingClient, repo: str, release_id: int) -> Iterator[object]:
    """Yield every listed asset row of one release, one validated page at a time.

    This owns only page shape and exhaustion: a short page ends the listing, and a
    full final page leaves it incomplete. Callers own row policy and must consume
    the whole iterator before acting on what it lists.
    """
    for page in range(1, MAX_ASSET_PAGES + 1):
        rows = client.json(f"repos/{repo}/releases/{release_id}/assets"
                           f"?per_page={ASSET_PAGE_SIZE}&page={page}", limit=MAX_RELEASE_PAGE_BYTES)
        if not isinstance(rows, list) or len(rows) > ASSET_PAGE_SIZE:
            raise VerificationError("github_release_assets_invalid", ASSETS_STAGE)
        yield from rows
        if len(rows) < ASSET_PAGE_SIZE:
            return
    raise VerificationError("github_release_assets_pagination_incomplete", ASSETS_STAGE)
