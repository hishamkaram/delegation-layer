"""Identify unfinished markers in skill bodies."""

from __future__ import annotations

import re
from typing import Iterator

from scripts.maintainability.skills.document import SkillDocument


PLACEHOLDER_RE = re.compile(
    r"(?<![A-Za-z0-9_])(?:TODO|FIXME|TBD|PLACEHOLDER)(?![A-Za-z0-9_])"
    r"|<YOUR_[A-Z0-9_]+>"
    r"|\{\{[A-Z0-9_.-]+\}\}"
)


def validate_markers(document: SkillDocument) -> Iterator[str]:
    for line_number, line in enumerate(
        document.body.splitlines(), start=document.body_start_line
    ):
        for marker in PLACEHOLDER_RE.finditer(line):
            yield (
                f"{document.path}:{line_number}: unfinished scaffold marker "
                f"{marker.group(0)!r}; replace it or remove it"
            )
