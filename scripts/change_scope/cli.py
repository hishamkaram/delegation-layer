"""Choose content-only CI only when every changed Git entry is recognized prose/artwork."""

from __future__ import annotations

import argparse
from pathlib import Path
import sys

if __package__ in (None, ""):
    sys.path.insert(0, str(Path(__file__).resolve().parents[2]))

from scripts.change_scope.changes import ScopeError
from scripts.change_scope import revisions


def main() -> int:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--event", required=True)
    parser.add_argument("--base", default="")
    parser.add_argument("--head", default="")
    parser.add_argument("--repository", type=Path, default=Path.cwd())
    parser.add_argument("--output", type=Path, required=True)
    args = parser.parse_args()
    try:
        full = revisions.select_full(repository=args.repository, event=args.event, base=args.base, head=args.head)
        with args.output.open("a", encoding="ascii") as output:
            output.write(f"full={str(full).lower()}\n")
    except (ScopeError, OSError, UnicodeError) as error:
        print(f"CI scope selection failed: {error}", file=sys.stderr)
        return 1
    print("CI scope: " + ("full" if full else "content-only"))
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
