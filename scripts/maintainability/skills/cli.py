#!/usr/bin/env python3
"""Validate the repository's deliberately small skill format.

This checker is intentionally narrower than YAML or Markdown.  It validates
the two-line metadata contract, required repository skills and authority links,
local links, explicit scaffold markers, command-shaped ``make`` references and
the size of published skill files.
It does not attempt to render Markdown or infer the quality of a skill's prose.
"""

from __future__ import annotations

import argparse
from pathlib import Path
import sys
from typing import Iterable, Sequence

if __package__ in (None, ""):
    sys.path.insert(0, str(Path(__file__).resolve().parents[3]))

from scripts.maintainability.skills import cases
from scripts.maintainability.skills.commands import command_matches, read_make_targets, validate_commands
from scripts.maintainability.skills.document import SkillDocument, parse_skill
from scripts.maintainability.skills.layout import REQUIRED_SKILLS, skill_files, skill_path_error
from scripts.maintainability.skills.links import validate_links, validate_required_authority_links
from scripts.maintainability.skills.scaffolds import validate_markers
from scripts.maintainability.skills.size import validate_sizes


def verify(root: Path, required_skills: Sequence[str] = REQUIRED_SKILLS) -> list[str]:
    """Return deterministic diagnostics for a repository skill tree."""

    root = root.resolve(strict=False)
    errors: list[str] = []
    skills_root = root / "skills"
    if not skills_root.is_dir():
        return [f"{skills_root}: required skills directory does not exist"]

    files = skill_files(root)
    documents: list[SkillDocument] = []
    names: dict[str, Path] = {}
    for path in files:
        path_error = skill_path_error(path, root)
        if path_error is not None:
            errors.append(path_error)
            continue
        document, parse_errors = parse_skill(path)
        errors.extend(parse_errors)
        if document is None:
            continue
        documents.append(document)
        previous = names.get(document.name)
        if previous is not None:
            errors.append(
                f"{path}: duplicate skill name {document.name!r}; already declared by {previous}"
            )
        else:
            names[document.name] = path

    for required in required_skills:
        required_path = root / "skills" / required / "SKILL.md"
        path_error = skill_path_error(required_path, root, required=True)
        if path_error is not None:
            errors.append(path_error)

    make_targets, make_error = read_make_targets(root / "Makefile")
    if make_error is not None:
        if any(next(command_matches(document.body), None) is not None for document in documents):
            errors.append(f"{root / 'Makefile'}: cannot read Makefile: {make_error}")
    for document in documents:
        errors.extend(validate_links(document, root))
        errors.extend(validate_required_authority_links(document, root))
        errors.extend(validate_markers(document))
        errors.extend(validate_commands(document, make_targets))
        errors.extend(cases.check_skill(document.path.parent))
    errors.extend(validate_sizes(root))
    return sorted(set(errors))


def main(argv: Iterable[str] | None = None) -> int:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument(
        "root",
        nargs="?",
        type=Path,
        help="repository root (default: the parent of scripts/)",
    )
    args = parser.parse_args(list(argv) if argv is not None else None)
    root = args.root or Path(__file__).resolve().parents[3]
    errors = verify(root)
    if errors:
        for error in errors:
            print(f"verify-skills: {error}", file=sys.stderr)
        return 1
    count = len(skill_files(root.resolve(strict=False)))
    print(f"verify-skills: checked {count} skill(s)")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
