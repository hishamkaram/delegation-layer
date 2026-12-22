"""Validate explicit make references against the repository Makefile."""

from __future__ import annotations

from dataclasses import dataclass
from collections import Counter
import re
from pathlib import Path
from typing import Iterator

from scripts.maintainability.skills.document import SkillDocument, line_number


MAKE_WORD_RE = re.compile(r"(?<![A-Za-z0-9_./-])make(?![A-Za-z0-9_.-])", re.IGNORECASE)
COMMAND_LINE_RE = re.compile(r"^(?:[-*+]\s+)?(?:\$[ \t]*)?make(?:[ \t]+|$)", re.IGNORECASE)
PLANNED_COMMAND_RE = re.compile(
    r"(?:\[\s*planned\s*\]|\(\s*planned\s*\))", re.IGNORECASE
)


@dataclass(frozen=True)
class MakeOccurrence:
    line: int
    target: str | None
    source: str
    syntax_error: str | None


def read_make_targets(makefile: Path) -> tuple[set[str], str | None]:
    try:
        lines = makefile.read_text(encoding="utf-8").splitlines()
    except (OSError, UnicodeError) as error:
        return set(), str(error)

    targets: set[str] = set()
    # A shared rule declares each name before the colon. Tab-prefixed lines are recipes.
    name = r"[A-Za-z0-9][A-Za-z0-9_.-]*"
    target_definition = re.compile(rf"^ *({name}(?:[ \t]+{name})*):(?::|[ \t;]|$)")
    for line in lines:
        match = target_definition.match(line)
        if match:
            targets.update(match.group(1).split())
    return targets, None


def _make_contexts(text: str) -> Iterator[tuple[str, int, str]]:
    """Yield code/command contexts that may contain a make invocation."""

    offset = 0
    in_fence = False
    for raw_line in text.splitlines(keepends=True):
        line = raw_line.rstrip("\r\n")
        stripped = line.lstrip()
        if stripped.startswith("```") or stripped.startswith("~~~"):
            in_fence = not in_fence
        elif in_fence or COMMAND_LINE_RE.match(stripped):
            if MAKE_WORD_RE.search(line):
                yield line, offset, line
        offset += len(raw_line)

    for inline in re.finditer(r"`([^`\n]+)`", text):
        segment = inline.group(1)
        if MAKE_WORD_RE.search(segment):
            line_start = text.rfind("\n", 0, inline.start()) + 1
            line_end = text.find("\n", inline.end())
            if line_end < 0:
                line_end = len(text)
            yield segment, inline.start(1), text[line_start:line_end]


def _make_occurrences(text: str) -> list[MakeOccurrence]:
    occurrences: list[MakeOccurrence] = []
    seen_offsets: set[int] = set()
    for segment, base_offset, source in _make_contexts(text):
        match = MAKE_WORD_RE.search(segment)
        if match is None:
            continue
        absolute_offset = base_offset + match.start()
        if absolute_offset in seen_offsets:
            continue
        seen_offsets.add(absolute_offset)
        command = PLANNED_COMMAND_RE.sub("", segment).strip()
        command = re.sub(r"^(?:[-*+]\s+)?(?:\$[ \t]*)?", "", command)
        parsed = re.fullmatch(r"make[ \t]+([A-Za-z0-9][A-Za-z0-9_.-]*)", command)
        syntax_error = None if parsed else (
            "unsupported make command shape; use exactly `make <target>` "
            "with no options, assignments, extra targets, or shell operators"
        )
        occurrences.append(MakeOccurrence(
            line_number(text, absolute_offset), parsed.group(1) if parsed else None,
            source, syntax_error,
        ))
    return occurrences


def command_matches(text: str) -> Iterator[tuple[int, str, str]]:
    """Yield valid one-target make references for callers that need matches."""

    for occurrence in _make_occurrences(text):
        if occurrence.target is not None:
            yield occurrence.line, occurrence.target, occurrence.source


def validate_commands(document: SkillDocument, make_targets: set[str]) -> Iterator[str]:
    occurrences = _make_occurrences(document.body)
    planned_lines = Counter(
        occurrence.line
        for occurrence in occurrences
        if PLANNED_COMMAND_RE.search(occurrence.source)
    )
    ambiguous_planned_lines: set[int] = set()
    for occurrence in occurrences:
        actual_line = document.body_start_line + occurrence.line - 1
        if occurrence.syntax_error is not None:
            yield f"{document.path}:{actual_line}: {occurrence.syntax_error}"
            continue
        if planned_lines[occurrence.line] and planned_lines[occurrence.line] != 1:
            if occurrence.line not in ambiguous_planned_lines:
                ambiguous_planned_lines.add(occurrence.line)
                yield (
                    f"{document.path}:{actual_line}: planned marker is ambiguous for multiple "
                    "make commands on the same line"
                )
        elif planned_lines[occurrence.line]:
            continue
        if occurrence.target not in make_targets:
            yield (
                f"{document.path}:{actual_line}: make target {occurrence.target!r} is not defined in Makefile; "
                "mark intentionally future work with [planned] or (planned)"
            )
