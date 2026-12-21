"""Require matching registry and GitHub latest versions for a default install."""

from __future__ import annotations

from dataclasses import dataclass


@dataclass(frozen=True)
class LatestDecision:
    npm_latest: str
    github_latest: str
    run_default: bool
    reason: str


def decide_latest(npm_latest: str, github_tag: str, tag: str) -> LatestDecision:
    github_latest = github_tag.removeprefix("v")
    target = tag.removeprefix("v")
    if npm_latest != target:
        return LatestDecision(npm_latest, github_tag, False, "npm_latest_differs_from_target")
    if github_latest != target:
        return LatestDecision(npm_latest, github_tag, False, "github_latest_differs_from_target")
    return LatestDecision(npm_latest, github_tag, True, "both_latest_equal_target")
