"""Reject acceptance modules that bypass identity-pinned directory ownership."""

from pathlib import Path
import sys

if __package__ in (None, ""):
    sys.path.insert(0, str(Path(__file__).resolve().parents[3]))

from scripts.maintainability.ownership import catalog
from scripts.maintainability.ownership.scan import find_violations


def main(argv: list[str] | None = None) -> int:
    paths = tuple(Path(value) for value in argv) if argv else catalog.production_paths()
    violations = find_violations(paths)
    if not argv:
        others = {catalog.STIMULUS_OWNER, *catalog.SCRIPT_DIRECTORY.rglob("*.py")} - set(paths)
        violations += find_violations(sorted(others), signals_only=True)
    for violation in violations:
        print(violation, file=sys.stderr)
    return 1 if violations else 0


if __name__ == "__main__":
    raise SystemExit(main(sys.argv[1:]))
