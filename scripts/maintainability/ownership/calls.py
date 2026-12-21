"""Check process creation and the directory and capture obligations of each call."""

import ast
from pathlib import Path

from scripts.maintainability.ownership import catalog
from scripts.maintainability.ownership.capture import keyword_violations
from scripts.maintainability.ownership.diagnostics import Violation, violation as violation_at
from scripts.maintainability.ownership.directory import directory_violations
from scripts.maintainability.ownership.references import (
    ControlledAliases, dotted_name, is_partial_reference, is_process_reference, references_for,
)


def _invalid_capture_binding(node: ast.Call) -> bool:
    keywords = {keyword.arg for keyword in node.keywords}
    return ("owner" in keywords) == ("capture_root" in keywords)


def _control_spawn(tree: ast.AST, call: ast.Call) -> bool:
    """Only the direct child assignment inside the canonical control operation."""
    if dotted_name(call.func) != "subprocess.Popen":
        return False
    for operation in ast.iter_child_nodes(tree):
        if not isinstance(operation, ast.FunctionDef) or operation.name != "run_bounded_command":
            continue
        for statement in operation.body:
            body = statement.body if isinstance(statement, ast.Try) else (statement,)
            for item in body:
                if (isinstance(item, ast.Assign) and item.value is call and len(item.targets) == 1
                        and isinstance(item.targets[0], ast.Name) and item.targets[0].id == "process"):
                    return True
    return False


def call_violations(
        path: Path,
        tree: ast.AST,
        aliases: ControlledAliases,
        owner_names: set[str],
        owner_type_names: set[str],
) -> list[Violation]:
    violations: list[Violation] = []
    for node in ast.walk(tree):
        if not isinstance(node, ast.Call):
            continue
        process_constructor = is_process_reference(node.func, aliases)
        if (is_partial_reference(node.func, aliases) and node.args and
                is_process_reference(node.args[0], aliases)):
            if _invalid_capture_binding(node):
                violations.append(violation_at(
                    path, node, "process-capture-owner",
                    "partial Processes factories require exactly one owner or capture_root binding"))
        references = references_for(node.func, aliases)
        subprocess_call = any(module == "subprocess" and symbol in catalog.SUBPROCESS_APIS
                              for module, symbol in references)
        if (subprocess_call and path != catalog.PROCESS_OWNER and path not in catalog.DIRECT_FIXTURE_SUBPROCESS_FILES
                and not (path == catalog.CONTROL_OWNER and _control_spawn(tree, node))):
            violations.append(violation_at(
                path, node, "direct-process-owner",
                "acceptance children must use the shared process owner "
                "(Process/Processes or run_bounded_command)"))
        violations.extend(directory_violations(
            path, node, aliases, subprocess_call, owner_names, owner_type_names))
        if process_constructor:
            if _invalid_capture_binding(node):
                violations.append(violation_at(
                    path, node, "process-capture-owner",
                    "Processes requires exactly one caller-owned owner or capture_root"))
        violations.extend(keyword_violations(path, node))
    return violations
