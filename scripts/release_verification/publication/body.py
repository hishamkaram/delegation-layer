"""Canonical GitHub provenance block and release notes presentation."""

from __future__ import annotations

from scripts.acceptance.evidence.source import VerificationError
from scripts.release_verification.publication.contract import STAGE, ReleaseSubject


def release_body(promotion: ReleaseSubject) -> str:
    """Human-readable CI provenance and exact delivered file digests."""
    locator = promotion.locator
    return "\n".join((
        "Built distribution",
        f"Source: {promotion.manifest.source.commit}",
        f"CI: https://github.com/{locator.repository}/actions/runs/{locator.run_id}",
        f"Artifact: {locator.artifact_id} (producer attempt {locator.run_attempt})",
        "",
        *(f"{item.sha256}  {item.name}" for item in promotion.subjects),
    ))


# The verification block's reserved summary; it appears exactly once in an accepted composed body.
VERIFICATION_SUMMARY = "<summary>Build verification details</summary>"


_VERIFICATION_OPENER = f"<details>\n{VERIFICATION_SUMMARY}\n\n```text\n"


_VERIFICATION_CLOSER = "\n```\n\n</details>\n"


def verification_block(canonical: str) -> str:
    """Return the ``release_body`` text ``canonical`` byte for byte inside the block that ends a composed body."""
    return _VERIFICATION_OPENER + canonical + _VERIFICATION_CLOSER


def release_text(notes: object, promotion: ReleaseSubject) -> str:
    """Compose untrusted human ``notes`` first and the exact verification block last.

    The notes are presentation only. They must be non-blank text that does not
    contain the reserved summary, so the composed body has exactly one block.
    """
    if type(notes) is not str or not notes.strip() or VERIFICATION_SUMMARY in notes:
        raise VerificationError("candidate_release_notes_invalid", STAGE)
    return notes.rstrip() + "\n\n" + verification_block(release_body(promotion))


def release_body_matches(body: str, canonical: str) -> bool:
    """Whether ``body`` is exactly the ``release_body`` text ``canonical`` or human text ending in its block.

    The block must close the body, start on a new line after non-blank text,
    and hold the only reserved summary. The human text before it may differ in
    any way, including its line endings; the block may not differ by one byte.
    """
    if body == canonical:
        return True
    block = verification_block(canonical)
    prefix = body.removesuffix(block)
    return (len(prefix) < len(body) and prefix.endswith("\n") and bool(prefix.strip())
            and body.count(VERIFICATION_SUMMARY) == 1)
