"""Refuse release directories with unbounded entries."""

from __future__ import annotations

from pathlib import Path
import os

from scripts.acceptance.evidence.source import VerificationError


MAX_TREE_ENTRIES = 4096


def _bounded_children(path: Path, limit: int = MAX_TREE_ENTRIES) -> list[Path]:
    children: list[Path] = []
    try:
        with os.scandir(path) as entries:
            for entry in entries:
                if len(children) >= limit:
                    raise VerificationError("directory_too_large", "bounded-walk")
                children.append(Path(entry.path))
    except VerificationError:
        raise
    except OSError:
        raise VerificationError("directory_unreadable", "bounded-walk") from None
    return children
