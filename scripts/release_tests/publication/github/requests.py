"""Expected GitHub operations for a candidate delivery."""

from __future__ import annotations

from scripts.release_verification.candidate.inventory import payload_paths
from scripts.release_tests.candidate.identity import REPOSITORY, VERSION
from scripts.release_tests.publication.github.fixture import TAG


NAMES = payload_paths(VERSION)


CREATE = f"POST repos/{REPOSITORY}/releases"


# The read-only notes generation; it saves nothing on GitHub.
GENERATE = f"POST repos/{REPOSITORY}/releases/generate-notes"


TAG_REFS = f"GET repos/{REPOSITORY}/git/matching-refs/tags/{TAG}"


CREATE_REF = f"POST repos/{REPOSITORY}/git/refs"


UPLOAD = f"UPLOAD {TAG}"


LIST = f"GET repos/{REPOSITORY}/releases?per_page=30&page=1"


LATEST = f"GET repos/{REPOSITORY}/releases/latest"


# The fixture's first created release.
CREATED = 501


def by_id(release_id: int) -> str:
    return f"GET repos/{REPOSITORY}/releases/{release_id}"
