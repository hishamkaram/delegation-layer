"""Guard ownership of directory creation, registration and removal."""

import ast
from pathlib import Path

from scripts.maintainability.ownership import catalog
from scripts.maintainability.ownership.diagnostics import Violation, violation as violation_at
from scripts.maintainability.ownership.references import ControlledAliases, is_owner_reference, owner_receiver, references_for


def _is_directory_removal(node: ast.Call, aliases: ControlledAliases) -> bool:
    if references_for(node.func, aliases) & catalog.DIRECTORY_REMOVAL_REFERENCES:
        return True
    return isinstance(node.func, ast.Attribute) and node.func.attr == "rmdir"


def _argv_argument(node: ast.Call) -> ast.AST | None:
    if node.args:
        return node.args[0]
    for keyword in node.keywords:
        if keyword.arg == "args":
            return keyword.value
    return None


def _literal_recursive_rm(node: ast.Call, subprocess_call: bool) -> bool:
    if not subprocess_call:
        return False
    argv = _argv_argument(node)
    if not isinstance(argv, (ast.List, ast.Tuple)) or not argv.elts:
        return False
    command = argv.elts[0]
    if not isinstance(command, ast.Constant) or not isinstance(command.value, str):
        return False
    if command.value.rsplit("/", 1)[-1] != "rm":
        return False
    for element in argv.elts[1:]:
        if not isinstance(element, ast.Constant) or not isinstance(element.value, str):
            continue
        option = element.value
        if option == "--":
            break
        if option in {"--recursive", "-r", "-R"}:
            return True
        if option.startswith("-") and not option.startswith("--") and ("r" in option[1:] or "R" in option[1:]):
            return True
    return False


def directory_violations(
        path: Path, node: ast.Call, aliases: ControlledAliases, subprocess_call: bool,
        owner_names: set[str], owner_type_names: set[str],
) -> list[Violation]:
    violations: list[Violation] = []
    if _is_directory_removal(node, aliases) and path not in catalog.DIRECTORY_REMOVAL_FILES:
        violations.append(violation_at(
            path, node, "recursive-removal",
            "acceptance code must remove disposable directories through the shared owner"))
    if _literal_recursive_rm(node, subprocess_call):
        violations.append(violation_at(
            path, node, "subprocess-removal",
            "literal recursive rm subprocess calls are forbidden; use the shared owner"))
    if (isinstance(node.func, ast.Attribute) and node.func.attr == "register" and
            owner_receiver(node.func.value, owner_names, owner_type_names, aliases)):
        violations.append(violation_at(
            path, node, "legacy-register",
            "DirectoryOwner.register is forbidden; use create or adopt_created"))
    if is_owner_reference(node.func, "remove_owned_directory", aliases) and (
            len(node.args) != 1 or any(keyword.arg in {"directory", "parent"}
                                       for keyword in node.keywords)):
        violations.append(violation_at(
            path, node, "path-only-removal",
            "remove_owned_directory requires one identity token"))
    return violations
