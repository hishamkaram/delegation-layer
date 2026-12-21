"""Validate GitHub endpoints and form direct gh API commands."""

from __future__ import annotations

from scripts.acceptance.evidence.source import VerificationError


API_VERSION = "2026-03-10"


def _require_endpoint(endpoint: str) -> None:
    if (endpoint != "user" and not endpoint.startswith("repos/")
            and not endpoint.startswith("users/")):
        raise VerificationError("github_endpoint_invalid", "github-api")


def _api_argv(endpoint: str, method: str, accept: str) -> list[str]:
    """The fixed ``gh api`` command; callers append their own options after the endpoint."""
    return ["gh", "api", "--method", method, "-H", f"Accept: {accept}",
            "-H", f"X-GitHub-Api-Version: {API_VERSION}", endpoint]
