"""Distinguish runtime raw capture authority from schema-only declarations."""

import ast
from pathlib import Path

from scripts.maintainability.ownership.diagnostics import Violation, violation as violation_at
from scripts.maintainability.ownership.references import leaf_name
from scripts.maintainability.ownership.schema import typed_dict_field_targets


RAW_CAPTURE_NAMES = frozenset({
    "raw_process_captures", "raw_process_captures_owned",
    "raw_process_captures_path", "raw_process_captures_directory",
})


def authority_violations(path: Path, tree: ast.Module) -> list[Violation]:
    violations: list[Violation] = []
    schema_fields = typed_dict_field_targets(tree)
    for node in ast.walk(tree):
        if isinstance(node, (ast.Name, ast.Attribute)) and node not in schema_fields:
            name = leaf_name(node)
            if name in RAW_CAPTURE_NAMES:
                violations.append(violation_at(
                    path, node, "raw-capture-authority",
                    "raw process capture cleanup requires an identity token"))
    return violations


def keyword_violations(path: Path, node: ast.Call) -> list[Violation]:
    violations: list[Violation] = []
    for keyword in node.keywords:
        if keyword.arg in RAW_CAPTURE_NAMES:
            violations.append(violation_at(
                path, keyword, "raw-capture-authority",
                "raw process capture cleanup requires raw_process_captures_token"))
    return violations
