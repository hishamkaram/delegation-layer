"""Path relationships in one creation-ordered directory registry."""

from collections.abc import Iterable
from pathlib import Path

from scripts.acceptance.directories.policy import require


def require_creation_order(paths: Iterable[Path]) -> None:
    """Each root occurs once and precedes its descendants."""
    parents: set[Path] = set()
    seen: set[Path] = set()
    for path in paths:
        require(path not in seen, "acceptance cleanup has duplicate owned directories")
        require(path not in parents, "owned directories must be in creation order")
        seen.add(path)
        parents.update(path.parents)


def retained_children(root: Path, paths: Iterable[Path]) -> set[str]:
    """Return the direct names needed to keep every registered descendant reachable."""
    children: set[str] = set()
    for path in paths:
        if root not in path.parents:
            continue
        # A lexical prefix alone does not prove descent. Check the entire
        # connection before opening even its first directory for cleanup.
        parts = path.relative_to(root).parts
        require(".." not in parts, "registered directory must stay under its cleanup root")
        children.add(parts[0])
    return children
