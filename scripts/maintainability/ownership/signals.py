"""Reject direct signal delivery and process-group control in maintained Python."""

import ast
from pathlib import Path

from scripts.maintainability.ownership import catalog
from scripts.maintainability.ownership.diagnostics import Violation, violation
from scripts.maintainability.ownership.references import (
    ControlledAliases, collect_controlled_aliases, dotted_name, import_aliases, references_for,
)


def _literal_probe(call: ast.Call) -> bool:
    if call.keywords or len(call.args) != 2:
        return False
    target, number = call.args
    return (isinstance(target, (ast.Name, ast.Attribute, ast.Subscript))
            and isinstance(number, ast.Constant) and type(number.value) is int and number.value == 0)


def _permitted_delivery(path: Path, scope: str, call: ast.Call) -> bool:
    """Only the exact direct-child reapers and fixed lifetime self-stimuli own these calls."""
    if call.keywords:
        return False
    name = dotted_name(call.func)
    if path == catalog.CONTROL_OWNER:
        return scope == "_kill_wait_bounded_command" and name == "process.kill" and not call.args
    if path == catalog.PACKAGE_DIRECTORY / "private_cli" / "capture.py":
        if scope == "_request_stack_dump":
            return (name == "process.send_signal" and len(call.args) == 1
                    and dotted_name(call.args[0]) == "signal.SIGQUIT")
        return (scope in {"_reap_private_control_process", "reap_captured_process"}
                and name == "process.kill" and not call.args)
    if path == catalog.TEST_RUNNER_OWNER:
        return scope == "_stop_module" and name in {"process.terminate", "process.kill"} and not call.args
    if path != catalog.STIMULUS_OWNER or name != "signal.raise_signal" or len(call.args) != 1:
        return False
    actual = dotted_name(call.args[0])
    if scope == "_capture":
        return actual == "signal.SIGTERM"
    return scope in {"receive", "interrupt_unwinding"} and actual in {
        "signal.SIGTERM", "signal.SIGHUP", "signal.SIGINT",
    }


def _forbidden(path: Path, scope: str, call: ast.Call, aliases: ControlledAliases) -> bool:
    references = references_for(call.func, aliases)
    starts = any(module == "subprocess" and name in catalog.SUBPROCESS_APIS for module, name in references)
    if starts and any(key.arg == "process_group" for key in call.keywords):
        return True
    deliveries = references & catalog.SIGNAL_OPERATIONS
    if deliveries == {("os", "kill")} and _literal_probe(call):
        return False
    direct = any(module == "subprocess" and name in catalog.SIGNAL_METHODS for module, name in references)
    return bool(deliveries or direct) and not _permitted_delivery(path, scope, call)


def _inline_delivery(node: ast.List | ast.Tuple) -> bool:
    """Recognize literal Python -c arguments, without treating ordinary diagnostic strings as calls."""
    for index, flag in enumerate(node.elts[:-1]):
        if not isinstance(flag, ast.Constant) or flag.value != "-c":
            continue
        code = node.elts[index + 1]
        if not isinstance(code, ast.Constant) or not isinstance(code.value, str):
            continue
        try:
            tree = ast.parse(code.value)
        except SyntaxError:
            continue  # This may be a shell -c invocation.
        aliases = import_aliases(tree)
        collect_controlled_aliases(tree, aliases)
        if any(isinstance(call, ast.Call) and _forbidden(Path(), "", call, aliases) for call in ast.walk(tree)):
            return True
    return False


def violations(path: Path, tree: ast.AST, aliases: ControlledAliases) -> list[Violation]:
    found = []

    def visit(node: ast.AST, scope: str):
        if isinstance(node, (ast.FunctionDef, ast.AsyncFunctionDef)):
            scope = node.name
        if ((isinstance(node, ast.Call) and _forbidden(path, scope, node, aliases))
                or (isinstance(node, (ast.List, ast.Tuple)) and _inline_delivery(node))):
            found.append(violation(path, node, "direct-signal",
                                   "native interruptions and process groups require their lifetime owner"))
        for child in ast.iter_child_nodes(node):
            visit(child, scope)

    visit(tree, "")
    return found
