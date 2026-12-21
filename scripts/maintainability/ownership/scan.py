"""Read each governed source once and combine ordered diagnostics."""

import ast
from pathlib import Path

from scripts.maintainability.ownership.calls import call_violations
from scripts.maintainability.ownership.capture import authority_violations
from scripts.maintainability.ownership.definitions import definition_violations
from scripts.maintainability.ownership.diagnostics import Violation
from scripts.maintainability.ownership.references import collect_controlled_aliases, import_aliases, receiver_names
from scripts.maintainability.ownership import signals


def find_violations(paths: tuple[Path, ...] | list[Path], *, signals_only: bool = False) -> tuple[Violation, ...]:
    violations: list[Violation] = []
    for candidate in paths:
        path = Path(candidate).resolve()
        try:
            tree = ast.parse(path.read_text(encoding="utf-8"), filename=str(path))
        except (OSError, SyntaxError) as error:
            violations.append(Violation(path, 0, 0, "source", str(error)))
            continue

        aliases = import_aliases(tree, path)
        collect_controlled_aliases(tree, aliases)
        violations.extend(signals.violations(path, tree, aliases))
        if signals_only:
            continue
        violations.extend(definition_violations(path, tree))
        owner_names, owner_type_names = receiver_names(tree, aliases)
        violations.extend(call_violations(path, tree, aliases, owner_names, owner_type_names))
        violations.extend(authority_violations(path, tree))

    return tuple(sorted(violations, key=lambda item: (str(item.path), item.line,
                                                       item.column, item.kind)))
