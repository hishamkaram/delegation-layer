"""Resolve the Git comparison for each event before applying the content policy."""

from __future__ import annotations

import os
from pathlib import Path
import re
import subprocess

from scripts.change_scope.changes import ScopeError, parse_changes
from scripts.change_scope.selection import requires_full


OBJECT_ID = re.compile(r"(?:[0-9a-f]{40}|[0-9a-f]{64})\Z")


def git_output(repository: Path, *, arguments: tuple[str, ...]) -> bytes:
    environment = {**os.environ, "GIT_OPTIONAL_LOCKS": "0", "GIT_TERMINAL_PROMPT": "0"}
    try:
        result = subprocess.run(
            ["git", *arguments], cwd=repository, env=environment,
            stdin=subprocess.DEVNULL, capture_output=True, timeout=30, check=False)
    except (OSError, subprocess.TimeoutExpired) as error:
        raise ScopeError("Git change inspection could not complete") from error
    if result.returncode:
        raise ScopeError("Git change inspection failed; required history must be available")
    return result.stdout


def select_full(*, repository: Path, event: str, base: str, head: str) -> bool:
    if event == "workflow_dispatch":
        return True
    if event not in ("pull_request", "push"):
        return True
    for revision in (base, head):
        if OBJECT_ID.fullmatch(revision) is None or set(revision) == {"0"}:
            raise ScopeError("CI change range is missing a valid commit identity")
        git_output(repository, arguments=("rev-parse", "--verify", revision + "^{commit}"))
    start = base
    if event == "pull_request":
        start = git_output(repository, arguments=("merge-base", base, head)).decode("ascii").strip()
        if OBJECT_ID.fullmatch(start) is None:
            raise ScopeError("Git did not return a valid merge base")
    raw = git_output(repository, arguments=("diff", "--raw", "--no-abbrev", "-z", "--no-renames",
                                            "--no-ext-diff", "--no-textconv", start, head, "--"))
    return requires_full(parse_changes(raw))
