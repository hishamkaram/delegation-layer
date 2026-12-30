"""Which test modules standard unittest discovery finds below one directory."""

from __future__ import annotations

from pathlib import Path
from types import ModuleType
import unittest


class SelectionError(Exception):
    """Discovery could not account for every test."""


class _RecordingLoader(unittest.TestLoader):
    """Standard discovery that also remembers which module each test came from."""

    def __init__(self) -> None:
        super().__init__()
        self.found: dict[str, int] = {}

    def loadTestsFromModule(self, module: ModuleType, *, pattern: str | None = None) -> unittest.TestSuite:
        suite = super().loadTestsFromModule(module, pattern=pattern)
        if count := suite.countTestCases():
            self.found[module.__name__] = self.found.get(module.__name__, 0) + count
        return suite


def discover(root: Path) -> list[str]:
    """Every module with tests below ``root``, named from the directory above it."""
    loader = _RecordingLoader()
    suite = loader.discover(str(root), "test_*.py", str(root))
    if loader.errors:
        raise SelectionError("\n".join(map(str, loader.errors)))
    if not loader.found:
        raise SelectionError(f"no tests below {root}")
    # A module that skips itself while loading, for example, has tests no module here would run.
    if suite.countTestCases() != sum(loader.found.values()):
        raise SelectionError("discovery found tests that belong to no loaded module")
    return [f"{root.name}.{module}" for module in loader.found]
