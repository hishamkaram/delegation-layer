"""Bind hosted publication to the trusted repository, workflow and run."""

from __future__ import annotations

from collections.abc import Mapping
from dataclasses import dataclass
from pathlib import Path
import re

from scripts.acceptance.evidence.source import VerificationError


STAGE = "publish-distribution"


REPOSITORY = "hishamkaram/delegation-layer"


@dataclass(frozen=True)
class HostedRun:
    repository: str
    run_id: int
    run_attempt: int
    commit: str


def hosted_run(environment: Mapping[str, str]) -> HostedRun:
    """Only the existing trusted release workflow on main may publish."""
    expected = {
        "GITHUB_REPOSITORY": REPOSITORY, "GITHUB_REF": "refs/heads/main",
        "GITHUB_EVENT_NAME": "workflow_dispatch",
        "GITHUB_WORKFLOW_REF": f"{REPOSITORY}/.github/workflows/release.yml@refs/heads/main",
    }
    if any(environment.get(name) != value for name, value in expected.items()):
        raise VerificationError("publication_run_untrusted", STAGE)
    for name in ("GITHUB_RUN_ID", "GITHUB_RUN_ATTEMPT"):
        if re.fullmatch(r"[1-9][0-9]{0,17}", environment.get(name, "")) is None:
            raise VerificationError("publication_run_untrusted", STAGE)
    commit = environment.get("GITHUB_SHA", "")
    if re.fullmatch(r"[0-9a-f]{40,64}", commit) is None:
        raise VerificationError("publication_run_untrusted", STAGE)
    return HostedRun(REPOSITORY, int(environment["GITHUB_RUN_ID"]),
                     int(environment["GITHUB_RUN_ATTEMPT"]), commit)


@dataclass(frozen=True)
class HostedPublication:
    artifact_id: int
    resume_published: bool
    run: HostedRun
    output_dir: Path
    checkout: Path

    def __post_init__(self) -> None:
        if type(self.artifact_id) is not int or self.artifact_id <= 0 or type(self.resume_published) is not bool:
            raise VerificationError("publication_input_invalid", STAGE)
