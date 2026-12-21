"""Pin a private capture root and identify retained failure paths."""

from pathlib import Path
import tempfile
import unittest
from typing import TypeGuard

from scripts.acceptance.directories import operations as directories_operations


def set_up_private_capture_root(test_case: unittest.TestCase) -> directories_operations.OwnedDirectory:
    temporary = tempfile.TemporaryDirectory(prefix="delegate-capture-root-test-")
    test_case.addCleanup(temporary.cleanup)
    root = Path(temporary.name)
    owner = directories_operations.DirectoryOwner()
    capture_root = owner.create(
        "private control capture root", root / "capture-root", root,
    )
    test_case.addCleanup(owner.rollback)
    return capture_root


def _string_paths(value: object) -> TypeGuard[tuple[str, ...]]:
    return isinstance(value, tuple) and all(isinstance(path, str) for path in value)


def exception_capture_paths(error: BaseException, attribute: str = "capture_paths") -> tuple[str, ...]:
    paths: object = getattr(error, attribute, None)
    if not _string_paths(paths):
        raise AssertionError("the capture failure must retain its exact capture path tuple")
    return paths
