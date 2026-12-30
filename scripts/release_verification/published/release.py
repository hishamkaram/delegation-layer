"""Read the latest GitHub release tag."""

from __future__ import annotations

from scripts.acceptance.evidence.source import VerificationError
from scripts.release_verification.ports import ConsumerPorts
from scripts.release_verification.transport.repeat import repeatable_read


def github_latest_tag(
        ports: ConsumerPorts, receipt: dict, repo: str, env: dict[str, str]) -> str:
    raw = repeatable_read(ports.run, receipt, "github-latest-release", [
        "gh", "api", f"repos/{repo}/releases/latest", "--jq", ".tag_name",
    ], env, budget=30)
    try:
        value = raw.decode("ascii").strip()
    except UnicodeError:
        raise VerificationError("github_latest_invalid", "github-latest") from None
    if not value.startswith("v") or len(value) > 32:
        raise VerificationError("github_latest_invalid", "github-latest")
    return value
