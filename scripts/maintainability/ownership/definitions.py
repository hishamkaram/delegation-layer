"""Require a single owner for directory and process lifecycle types."""

import ast
from pathlib import Path

from scripts.maintainability.ownership import catalog
from scripts.maintainability.ownership.diagnostics import Violation, violation as violation_at


def definition_violations(path: Path, tree: ast.Module) -> list[Violation]:
    violations: list[Violation] = []
    for node in ast.walk(tree):
        if (isinstance(node, ast.ClassDef) and node.name in catalog.PROCESS_LIFECYCLE_TYPES
                and path != catalog.PROCESS_OWNER):
            violations.append(violation_at(
                path, node, "duplicate-process-owner",
                "process lifecycle classes must be defined in the canonical process owner"))
        if (isinstance(node, ast.ClassDef) and node.name in catalog.DIRECTORY_LIFECYCLE_TYPES
                and path != catalog.DIRECTORY_OWNER):
            violations.append(violation_at(
                path, node, "duplicate-directory-owner",
                "directory lifecycle classes must be defined in the canonical directory owner"))
    return violations
