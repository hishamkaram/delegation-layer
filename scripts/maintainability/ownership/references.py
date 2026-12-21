"""Resolve imports, local bindings and directory receivers without executing source."""

import ast
from pathlib import Path

from scripts.maintainability.ownership import catalog


def leaf_name(node: ast.AST) -> str | None:
    if isinstance(node, ast.Name):
        return node.id
    if isinstance(node, ast.Attribute):
        return node.attr
    return None


def dotted_name(node: ast.AST) -> str | None:
    if isinstance(node, ast.Name):
        return node.id
    if isinstance(node, ast.Attribute):
        parent = dotted_name(node.value)
        if parent is not None:
            return f"{parent}.{node.attr}"
    return None


ControlledReference = tuple[str, str | None]
ControlledAliases = dict[str, set[ControlledReference]]


def _add_alias(
        aliases: ControlledAliases, name: str, reference: ControlledReference) -> None:
    aliases.setdefault(name, set()).add(reference)


def _controlled_reference(module: str, symbol: str) -> ControlledReference:
    return (catalog.OWNER_REFERENCE if module in catalog.OWNER_MODULES else module, symbol)


def _owner_module_prefix(module: str) -> bool:
    return any(owner == module or owner.startswith(module + ".")
               for owner in catalog.OWNER_MODULES)


def _absolute_import_module(node: ast.ImportFrom, path: Path | None) -> str | None:
    if not node.level:
        return node.module
    if path is None:
        return None
    try:
        relative = path.relative_to(catalog.SCRIPT_DIRECTORY)
    except ValueError:
        return None
    package = ("scripts", *relative.parent.parts)
    if node.level > len(package):
        return None
    parent = package[:len(package) - node.level + 1]
    return ".".join((*parent, node.module)) if node.module else ".".join(parent)


def _attribute_reference(module: str, name: str) -> ControlledReference:
    qualified = module + "." + name
    if _owner_module_prefix(qualified):
        return qualified, None
    return _controlled_reference(module, name)


def import_aliases(tree: ast.AST, path: Path | None = None) -> ControlledAliases:
    """Resolve one bounded set of import aliases used by the ownership gate."""

    aliases: ControlledAliases = {}
    for node in ast.walk(tree):
        if isinstance(node, ast.Import):
            for imported in node.names:
                if imported.name not in catalog.CONTROLLED_MODULES and not _owner_module_prefix(imported.name):
                    continue
                bound_name = imported.asname or imported.name
                _add_alias(aliases, bound_name, (imported.name, None))
        elif isinstance(node, ast.ImportFrom):
            module = _absolute_import_module(node, path)
            if module is None:
                continue
            for imported in node.names:
                if module in catalog.CONTROLLED_MODULES and ((module, imported.name) in catalog.SIGNAL_OPERATIONS
                        or imported.name in catalog.CONTROLLED_OWNER_REFERENCES or (
                        module in {"os", "shutil"} and
                        imported.name in {"rmdir", "rmtree", "removedirs"}
                ) or (module == "subprocess" and imported.name in catalog.SUBPROCESS_APIS)):
                    bound_name = imported.asname or imported.name
                    _add_alias(aliases, bound_name,
                               _controlled_reference(module, imported.name))
                elif module == catalog.PROCESS_FACTORY_MODULE and imported.name == catalog.PROCESS_FACTORY_NAME:
                    bound_name = imported.asname or imported.name
                    _add_alias(aliases, bound_name, (module, imported.name))
                else:
                    qualified = module + "." + imported.name
                    if _owner_module_prefix(qualified):
                        _add_alias(aliases, imported.asname or imported.name, (qualified, None))
    return aliases


def references_for(
        node: ast.AST | None,
        aliases: ControlledAliases,
) -> frozenset[ControlledReference]:
    """Return conservative controlled references without evaluating code."""

    if isinstance(node, ast.Name):
        references = aliases.get(node.id)
        if references:
            return frozenset(references)
        if node.id in catalog.CONTROLLED_DIRECT_NAMES:
            if node.id in catalog.CONTROLLED_OWNER_REFERENCES:
                return frozenset({(catalog.OWNER_REFERENCE, node.id)})
            if node.id == "rmdir":
                return frozenset({("os", node.id)})
            return frozenset({("shutil", node.id)})
        return frozenset()
    if isinstance(node, ast.Attribute):
        references = {
            _attribute_reference(module, node.attr)
            for module, symbol in references_for(node.value, aliases)
            if symbol is None
        }
        dotted = dotted_name(node)
        if dotted is not None:
            module, separator, name = dotted.rpartition(".")
            if separator and module in catalog.CONTROLLED_MODULES:
                references.add(_controlled_reference(module, name))
        if not references and node.attr in catalog.SIGNAL_METHODS:
            # Keep a bound process method visible through a local assignment.
            references.add(("subprocess", node.attr))
        return frozenset(references)
    return frozenset()


def collect_controlled_aliases(tree: ast.AST, aliases: ControlledAliases) -> None:
    """Propagate a conservative may-alias set through simple name assignments."""

    changed = True
    while changed:
        changed = False
        for node in ast.walk(tree):
            if not isinstance(node, (ast.Assign, ast.AnnAssign)):
                continue
            targets = node.targets if isinstance(node, ast.Assign) else (node.target,)
            references = references_for(node.value, aliases)
            if not references:
                continue
            for target in targets:
                if not isinstance(target, ast.Name):
                    continue
                known = aliases.setdefault(target.id, set())
                additions = set(references) - known
                if additions:
                    known.update(additions)
                    changed = True


def is_owner_reference(
        node: ast.AST, symbol: str, aliases: ControlledAliases) -> bool:
    return (catalog.OWNER_REFERENCE, symbol) in references_for(node, aliases)


def is_process_reference(node: ast.AST, aliases: ControlledAliases) -> bool:
    return is_owner_reference(node, "Processes", aliases)


def is_partial_reference(node: ast.AST, aliases: ControlledAliases) -> bool:
    return (catalog.PROCESS_FACTORY_MODULE, catalog.PROCESS_FACTORY_NAME) in references_for(node, aliases)


def owner_receiver(
        node: ast.AST,
        owner_names: set[str],
        owner_type_names: set[str],
        aliases: ControlledAliases,
) -> bool:
    if is_owner_reference(node, "DirectoryOwner", aliases):
        return True
    value = leaf_name(node)
    if value is None:
        return False
    return value in owner_names or value in owner_type_names or value == "owner" or \
        value.endswith("_owner") or value.endswith("_ownership")


def owned_directory_constructor(
        node: ast.AST | None, aliases: ControlledAliases) -> bool:
    if not isinstance(node, ast.Call):
        return False
    return is_owner_reference(node.func, "DirectoryOwner", aliases)


def receiver_names(tree: ast.AST, aliases: ControlledAliases) -> tuple[set[str], set[str]]:
    owner_type_names = {
        name for name, references in aliases.items()
        if (catalog.OWNER_REFERENCE, "DirectoryOwner") in references
    }
    owner_type_names.add("DirectoryOwner")
    owner_names: set[str] = set()
    for node in ast.walk(tree):
        if isinstance(node, ast.Assign) and owned_directory_constructor(node.value, aliases):
            for target in node.targets:
                name = leaf_name(target)
                if name is not None:
                    owner_names.add(name)
        elif isinstance(node, ast.AnnAssign) and owned_directory_constructor(node.value, aliases):
            name = leaf_name(node.target)
            if name is not None:
                owner_names.add(name)
    return owner_names, owner_type_names
