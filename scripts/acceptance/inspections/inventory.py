"""Resolve inspection journal directories to attempted tasks before reading their histories."""

from __future__ import annotations

from scripts.acceptance.evidence.records import _read_control_record
from scripts.acceptance.evidence.validation import AcceptanceFailure
from scripts.acceptance.evidence.validation import _task_identity
from scripts.acceptance.evidence.validation import require
from scripts.acceptance.workspaces.admission.evidence import _inspection_request_identity
from pathlib import Path
from typing import Callable
from collections.abc import Set


def journal_paths(state: Path, known_root: Callable[[], str],
                  dispatch_attempts: Set[str]) -> dict[str, list[Path]]:
    parent = state / "inspections"
    try:
        parent.lstat()
    except FileNotFoundError:
        return {}
    except OSError as error:
        raise AcceptanceFailure(f"cannot inspect inspection journal parent: {error}") from error
    require(parent.is_dir() and not parent.is_symlink(),
            "inspection journal parent is not a regular directory")
    root = known_root()
    paths: dict[str, list[Path]] = {}
    for path in parent.iterdir():
        require(_task_identity(path.name), "inspection journal has an invalid task identity")
        require(path.is_dir() and not path.is_symlink(),
                "inspection journal task entry is not a regular directory")
        request = _read_control_record(
            path / "request.json", f"inspection request for {path.name}")
        identity = _inspection_request_identity(
            state, root, request, path.name,
            f"inspection request for {path.name}")
        task = identity["task_id"]
        require(task in dispatch_attempts,
                "inspection journal exists for an unattempted task")
        paths.setdefault(task, []).append(path)
    return paths
