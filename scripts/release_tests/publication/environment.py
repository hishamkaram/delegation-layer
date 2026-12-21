"""Trusted workflow environment and isolated credential sentinels."""

import os

from scripts.release_tests.candidate.identity import COMMIT, REPOSITORY


SECRETS = {"GH_TOKEN": "github-private-canary", "HOMEBREW_TAP_TOKEN": "tap-private-canary",
           "NPM_TOKEN": "npm-private-canary"}


def environment(**changes):
    return {"GITHUB_REPOSITORY": REPOSITORY, "GITHUB_REF": "refs/heads/main",
            "GITHUB_EVENT_NAME": "workflow_dispatch", "GITHUB_RUN_ID": "7001", "GITHUB_RUN_ATTEMPT": "2",
            "GITHUB_SHA": COMMIT,
            "GITHUB_WORKFLOW_REF": f"{REPOSITORY}/.github/workflows/release.yml@refs/heads/main",
            "PATH": os.environ["PATH"], **SECRETS, **changes}
