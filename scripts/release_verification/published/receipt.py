"""Describe the verification claim and limits of each consumer."""

from __future__ import annotations

from scripts.release_verification.receipt import new_receipt
from scripts.release_verification.published.contract import PublishedRequest


CLAIM = "published-consumer-install"


_LIMITS = {
    "npm": [
        "Executed package identity relies on npm's registry integrity check; the packed tarball is "
        "separately bound to registry metadata.",
    ],
    "homebrew": [
        "The Homebrew installation is retained, not uninstalled; run only on an ephemeral macOS runner.",
        "Default-path supervisor state is not observed for the Homebrew layout.",
    ],
}


def _new_published_receipt(request: PublishedRequest, gate: str) -> dict:
    receipt = new_receipt(gate, request.tag, request.source_revision)
    receipt["claim"] = CLAIM
    receipt["published"] = {
        "channel": request.channel, "status": "partial", "verified": {},
        "retry": "reruns verify the same published artifacts; nothing is published or invoked with providers",
    }
    receipt["unresolved_limits"] = [
        "No authenticated provider acceptance or task execution; CLI checks cover versions, "
        "providers, capabilities and default-path state only.",
        "Descendant process closure of package-manager children is not proven; any failure retains "
        "the workspace for investigation.",
        *_LIMITS[request.channel],
    ]
    return receipt
