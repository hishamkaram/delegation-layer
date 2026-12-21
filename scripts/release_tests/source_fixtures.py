"""Owned fixture Git histories and bounded Git commands through the tree owner."""

from __future__ import annotations

import os
from pathlib import Path

from scripts.release_tests.release_fixture import FixtureTree
from scripts.acceptance.evidence.source import command


class SourceRepository:
    """One fixture Git repository, new or cloned, whose linear history the case commits."""

    def __init__(self, tree: FixtureTree, name: str, *, clone_of: SourceRepository | None = None):
        self.tree = tree
        self.path = tree.root / name
        if clone_of is None:
            self.path.mkdir()
            self.git("init", "--quiet", "--initial-branch", "main")
        else:
            git(tree.root, "clone", "--quiet", "--", str(clone_of.path), str(self.path), tree=tree)

    def git(self, *arguments: str) -> str:
        return git(self.path, *arguments, tree=self.tree)

    def commit(self, files: dict[str, bytes], message: str) -> str:
        for relative, data in files.items():
            target = self.path / relative
            target.parent.mkdir(parents=True, exist_ok=True)
            target.write_bytes(data)
        self.git("add", "--all")
        self.git("commit", "--quiet", "-m", message)
        return self.git("rev-parse", "HEAD")

    def tree_of(self, commit: str) -> str:
        return self.git("rev-parse", f"{commit}^{{tree}}")


COMMAND_TIMEOUT_SECONDS = 120


GIT_ENVIRONMENT = {
    "GIT_CONFIG_GLOBAL": os.devnull, "GIT_CONFIG_NOSYSTEM": "1", "GIT_AUTHOR_NAME": "Fixture",
    "GIT_AUTHOR_EMAIL": "fixture@example.invalid", "GIT_COMMITTER_NAME": "Fixture",
    "GIT_COMMITTER_EMAIL": "fixture@example.invalid", "GIT_AUTHOR_DATE": "2026-01-01T00:00:00Z",
    "GIT_COMMITTER_DATE": "2026-01-01T00:00:00Z",
}


def git(repository: Path, *arguments: str, tree: FixtureTree) -> str:
    """Run one finite fixture Git command; an unproven child closure is recorded on ``tree``."""
    environment = {"PATH": os.environ["PATH"], "HOME": str(repository), **GIT_ENVIRONMENT}
    # Detached automatic maintenance could recreate .git after the fixture tree was removed.
    output = tree.observe_operation(lambda: command(
        {"commands": []}, "fixture-git", ["git", "-c", "maintenance.auto=false", *arguments],
        environment, capture=True, timeout=COMMAND_TIMEOUT_SECONDS, cwd=repository))
    return output.decode().strip()
