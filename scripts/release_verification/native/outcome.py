"""Read the optional bounded native acceptance exit code."""

from __future__ import annotations

from pathlib import Path
import re

from scripts.acceptance.evidence.source import _bounded_file_bytes
from scripts.acceptance.evidence.source import VerificationError


def exit_code(path: str | None) -> int | None:
    if not path:
        return None
    try:
        raw = _bounded_file_bytes(Path(path), 16, "exit_code_file_invalid").decode("ascii")
    except (VerificationError, UnicodeError):
        return None
    return int(raw.strip()) if re.fullmatch(r"-?[0-9]{1,3}\n?", raw) else None
