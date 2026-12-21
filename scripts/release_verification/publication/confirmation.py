"""Bound observation retries after one npm publication attempt."""

from __future__ import annotations

from time import monotonic, sleep

from scripts.release_verification.publication.contract import Absent
from scripts.release_verification.publication.package import NpmPackage
from scripts.release_verification.publication.package import decide_npm
from scripts.acceptance.evidence.source import VerificationError
from scripts.release_verification.published.registry import PackageIdentity
from scripts.release_verification.publication.registry import STAGE, _Npm, _observe, _latest


# Admit read-only rounds for ten minutes after a known successful publish.
# An admitted round keeps all three READ_TIMEOUT budgets and may finish late:
# up to 180 seconds of reads, plus child cleanup, startup and validation overhead.
CONFIRMATION_WINDOW_SECONDS = 600


CONFIRMATION_INTERVAL_SECONDS = 10


def _confirm_published(npm: _Npm, expected: NpmPackage, release_commit: str) -> PackageIdentity:
    """Read until the exact package is listed with ``latest`` at it; never publish or retag.

    Only a successful listing without the target, or a valid ``latest`` naming
    another version, is pending; every error and conflict propagates at once.
    Rounds admitted before the post-publish deadline may finish after it.
    """
    deadline = monotonic() + CONFIRMATION_WINDOW_SECONDS
    while monotonic() < deadline:
        observed = _observe(npm, "candidate-npm-confirm", expected, release_commit)
        if observed is not Absent.ABSENT:
            # A positive identity only skips or refuses; this is never publication authority.
            decide_npm(expected=expected, observed=observed, resume_published=False)
            if _latest(npm, "candidate-npm-confirm-latest") == expected.version:
                return observed
        if monotonic() + CONFIRMATION_INTERVAL_SECONDS >= deadline:
            break
        sleep(CONFIRMATION_INTERVAL_SECONDS)
    raise VerificationError("candidate_npm_confirmation_pending", STAGE)
