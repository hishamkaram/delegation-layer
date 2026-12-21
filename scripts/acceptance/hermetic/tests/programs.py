"""Finite source fixtures whose installed files are never opened for reading."""

from contextlib import contextmanager
import os
from pathlib import Path
import shutil
from unittest.mock import patch


@contextmanager
def forbid_program_content():
    original_open = Path.open
    original_copy = shutil.copyfile

    def reject(path):
        path = Path(path)
        if path.is_file() and os.access(path, os.X_OK) and path.suffix not in (".py", ".go", ".sh"):
            raise AssertionError("installed program content accessed: " + str(path))

    def guarded_open(path, mode="r", *args, **kwargs):
        if "r" in mode or "+" in mode:
            reject(path)
        return original_open(path, mode, *args, **kwargs)

    def guarded_copy(source, destination, *args, **kwargs):
        reject(source)
        return original_copy(source, destination, *args, **kwargs)

    with patch.object(Path, "open", guarded_open), patch.object(shutil, "copyfile", guarded_copy), \
            patch("subprocess.Popen", side_effect=AssertionError("unexpected actor launch")):
        yield


def write_program(path):
    path.write_text("#!/bin/sh\nexit 0\n")  # Authored source, never a copied installation.
    path.chmod(0o700)
    return path


def source_tree(root):
    (root / "go.mod").write_text("module fixture\n")
    for name in ("delegate", "delegate-run", "provider", "pueue-fake", "harnessprobe", "scheduler-fixture"):
        write_program(root / name)
    return root
