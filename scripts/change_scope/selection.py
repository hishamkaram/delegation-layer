"""Decide whether a change range requires the complete CI chain."""

from __future__ import annotations

from pathlib import PurePosixPath

from scripts.change_scope.changes import Change


ROOT_PROSE = frozenset({"README.md", "CONTRIBUTING.md", "AGENTS.md"})
SKILL_DIRECTORIES = frozenset({
    "add-an-adapter", "agent-integration", "delegation-architect", "docs-updater",
    "go-concurrency", "go-implementer", "go-reviewer", "go-test-writer",
    "live-e2e", "supervisor-architect",
})
DIAGRAM_FILES = frozenset({
    "diagrams/SHA256SUMS",
    "diagrams/components/architecture.json",
    "diagrams/lead-interface/sequence.json",
    *(f"diagrams/{stem}/{name}" for stem in ("components", "lead-interface")
      for name in ("index.html", "light.svg", "dark.svg", "light.png", "dark.png")),
})


def content_path(path: str) -> bool:
    """One allowlist; unfamiliar files always retain the complete CI chain."""
    parts = PurePosixPath(path).parts
    if not parts or path.startswith("/") or any(part in ("", ".", "..") for part in path.split("/")):
        return False
    if path in ROOT_PROSE or path in DIAGRAM_FILES:
        return True
    if not path.endswith(".md"):
        return False
    if parts[0] == "docs":
        return len(parts) > 1 and parts[1] != "assets"
    if parts[0] == "agents":
        return len(parts) > 1
    if len(parts) > 2 and parts[0] == "skills":
        return parts[1] in SKILL_DIRECTORIES
    return len(parts) > 4 and parts[:4] == (
        "plugins", "delegation-layer", "skills", "agent-integration")


def requires_full(changes: tuple[Change, ...]) -> bool:
    if not changes:
        return True
    for change in changes:
        expected = {"A": ("000000", "100644"), "D": ("100644", "000000"),
                    "M": ("100644", "100644")}.get(change.status)
        if expected != (change.old_mode, change.new_mode) or not content_path(change.path):
            return True
    return False
