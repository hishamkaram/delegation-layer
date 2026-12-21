"""Identify repository skill locations and enforce root and symlink constraints."""

from __future__ import annotations

from pathlib import Path


REQUIRED_SKILLS: tuple[str, ...] = (
    "delegation-architect",
    "supervisor-architect",
    "go-implementer",
    "go-reviewer",
    "go-test-writer",
    "live-e2e",
    "go-concurrency",
    "docs-updater",
    "add-an-adapter",
)


def skill_files(root: Path) -> list[Path]:
    skills_root = root / "skills"
    if not skills_root.is_dir():
        return []
    # Keep symlink entries in the candidate list so verification can report
    # them instead of silently following or dropping them.
    candidates: set[Path] = set()
    for path in skills_root.rglob("*"):
        if path.name == "SKILL.md":
            candidates.add(path)
        elif path.is_symlink() and path.is_dir():
            candidates.add(path / "SKILL.md")
    return sorted(candidates)


def relative_to_root(path: Path, root: Path) -> bool:
    try:
        path.relative_to(root)
    except ValueError:
        return False
    return True


def skill_path_error(path: Path, root: Path, required: bool = False) -> str | None:
    if path.is_symlink():
        return f"{path}: SKILL.md must not be a symlink"
    try:
        relative = path.relative_to(root)
        current = root
        for part in relative.parts[:-1]:
            current /= part
            if current.is_symlink():
                return f"{path}: SKILL.md uses a symlinked directory ({current})"
        resolved = path.resolve(strict=False)
    except (OSError, RuntimeError) as error:
        return f"{path}: cannot resolve SKILL.md path: {error}"
    if not relative_to_root(resolved, root.resolve(strict=False)):
        return f"{path}: SKILL.md resolves outside the repository root ({resolved})"
    if not path.is_file():
        message = "required skill is missing" if required else "SKILL.md is missing or not a regular file"
        return f"{path}: {message}"
    return None
