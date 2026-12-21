"""Discover, bound and batch explicit source and workflow inputs."""

import os
from pathlib import Path
import subprocess

from scripts.maintainability.static import runtime


LANGUAGES = {"python": ".py", "javascript": ".mjs", "shell": ".sh"}


def source_paths(language: str, *, root: Path = runtime.ROOT) -> list[str]:
    result = subprocess.run(["go", "run", "./cmd/source-inventory", "--kind", language],
                            cwd=root, capture_output=True, check=False, timeout=120)
    if result.returncode:
        reason = result.stderr.decode(errors="replace").strip() if result.stderr else "no diagnostic output"
        raise ValueError(f"cannot enumerate {language} sources (exit {result.returncode}): {reason}")
    records = result.stdout.split(b"\0")
    if not records or records.pop() != b"" or not records:
        raise ValueError(f"{language} inventory is empty or not NUL terminated")
    paths = [os.fsdecode(record) for record in records]
    if len(set(paths)) != len(paths) or paths != sorted(paths):
        raise ValueError(f"{language} inventory contains duplicates or is unsorted")
    for path in paths:
        candidate = Path(path)
        if not candidate.is_absolute() or not candidate.is_relative_to(root) or candidate.suffix != LANGUAGES[language]:
            raise ValueError(f"invalid {language} inventory path: {path}")
    return paths


def batches(paths: list[str], *, byte_limit: int = 24000) -> list[list[str]]:
    result: list[list[str]] = []
    current: list[str] = []
    size = 0
    for path in paths:
        length = len(os.fsencode(path)) + 1
        if length > byte_limit:
            raise ValueError("source path exceeds the command argument budget")
        if current and size + length > byte_limit:
            result.append(current)
            current, size = [], 0
        current.append(path)
        size += length
    if current:
        result.append(current)
    return result


def workflow_paths() -> list[str]:
    paths = []
    for path in sorted((runtime.ROOT / ".github/workflows").iterdir()):
        if not path.is_file() or path.suffix not in (".yml", ".yaml"):
            continue
        paths.append(str(path))
    if not paths:
        raise ValueError("no supported workflow files found")
    return paths
