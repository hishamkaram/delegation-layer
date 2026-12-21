"""Keep caller error translations scoped to the Actions artifact stage."""

from __future__ import annotations

from collections.abc import Mapping

from scripts.acceptance.evidence.source import VerificationError


STAGE = "actions-artifacts"


def _refuse(code: str) -> VerificationError:
    return VerificationError(code, STAGE)


def refusal_code(error: VerificationError, codes: Mapping[str, str]) -> str | None:
    """The caller's own code for one of this module's refusals; None means the error must propagate unchanged."""
    return codes.get(error.code) if error.stage == STAGE else None
