"""Refuse an existing or overlapping publication directory."""

from __future__ import annotations

import os

from scripts.acceptance.evidence.source import VerificationError
from scripts.release_verification.publication.admission import STAGE, HostedPublication


def require_output_dir(request: HostedPublication) -> None:
    output, checkout = request.output_dir, request.checkout.resolve()
    if not output.is_absolute() or ".." in output.parts:
        raise VerificationError("candidate_publication_output_invalid", STAGE)
    if os.path.lexists(output):
        raise VerificationError("candidate_publication_output_exists", STAGE)
    resolved = output.parent.resolve() / output.name
    if resolved.is_relative_to(checkout) or checkout.is_relative_to(resolved):
        raise VerificationError("candidate_publication_output_overlap", STAGE)
