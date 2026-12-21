"""Validate inline Markdown destinations and required authority sections."""

from __future__ import annotations

import re
from pathlib import Path
from typing import Iterator

from scripts.maintainability.skills.document import SkillDocument, line_number
from scripts.maintainability.skills.layout import relative_to_root


# Require each skill's relevant authority sections, by destination and fragment,
# without interpreting its prose or expanding the supported Markdown syntax.
REQUIRED_AUTHORITY_LINKS: dict[str, tuple[str, ...]] = {
    "add-an-adapter": (
        "agents/_data/adapter-contract.md#2-launch-planning-and-preflight-policy",
        "agents/_data/adapter-contract.md#4-evidence-capture-and-publication-predicates",
    ),
    "go-reviewer": (
        "agents/_data/maintainability-contract.md#review-dimensions",
        "agents/_data/code-quality-floor.md#3-testing-and-verification-discipline",
    ),
    "live-e2e": (
        "agents/_data/maintainability-contract.md#provider-checks",
        "agents/_data/delegation-invariants.md#3-supervision-deadlines-and-forbidden-signals",
    ),
    "supervisor-architect": (
        "agents/_data/maintainability-contract.md#recovery-and-verification",
        "agents/_data/delegation-invariants.md#4-supervisor-admission-ordering",
    ),
}


def _markdown_links(text: str) -> Iterator[tuple[int, str | None, str | None]]:
    """Yield line, destination, and parse error for narrow inline links.

    Reference links are intentionally not parsed by this small checker; their
    syntax is reported separately so a broken reference cannot pass silently.
    Parentheses in a destination are balanced, while nested Markdown labels
    and full title parsing remain outside the supported syntax.
    """

    index = 0
    while index < len(text):
        if text[index] != "[" or (index > 0 and text[index - 1] == "!"):
            index += 1
            continue
        label_end = text.find("]", index + 1)
        if label_end < 0:
            index += 1
            continue
        next_index = label_end + 1
        if next_index < len(text) and text[next_index] == "[":
            reference_end = text.find("]", next_index + 1)
            if reference_end < 0:
                reference_end = next_index
            line = line_number(text, index)
            yield line, None, "reference-style Markdown links are unsupported; use an inline destination"
            index = reference_end + 1
            continue
        if next_index >= len(text) or text[next_index] != "(":
            index = label_end + 1
            continue

        cursor = next_index + 1
        if cursor < len(text) and text[cursor] == "<":
            closing = text.find(">", cursor + 1)
            if closing < 0 or "\n" in text[cursor:closing]:
                yield line_number(text, index), None, "unterminated angle-bracket link destination"
                index = cursor + 1
                continue
            if closing + 1 >= len(text) or text[closing + 1] != ")":
                yield line_number(text, index), None, "unsupported link destination; omit titles"
                index = closing + 1
                continue
            yield line_number(text, index), text[cursor:closing + 1], None
            index = closing + 2
            continue
        depth = 1
        while cursor < len(text) and depth:
            if text[cursor] == "\\" and cursor + 1 < len(text):
                cursor += 2
                continue
            if text[cursor] == "(":
                depth += 1
            elif text[cursor] == ")":
                depth -= 1
            cursor += 1
        line = line_number(text, index)
        if depth:
            yield line, None, "unterminated parenthesized Markdown link"
            index = cursor
            continue
        yield line, text[next_index + 1 : cursor - 1], None
        index = cursor


def _link_target(raw: str) -> tuple[str | None, str | None]:
    value = raw.strip()
    if value.startswith("<") and value.endswith(">"):
        value = value[1:-1]
    elif re.search(r"[\s<>]", value):
        return None, "unsupported link destination; use <path with spaces> and omit titles"
    if not value.strip():
        return None, "local link has an empty destination"
    return value, None


def _validate_reference_definitions(document: SkillDocument) -> Iterator[str]:
    definition = re.compile(r"^[ \t]{0,3}\[[^\]\n]+\]:", re.MULTILINE)
    for match in definition.finditer(document.body):
        line = document.body_start_line + line_number(document.body, match.start()) - 1
        yield (
            f"{document.path}:{line}: reference-style Markdown link definitions are unsupported; "
            "use an inline destination"
        )


def validate_links(document: SkillDocument, root: Path) -> Iterator[str]:
    text = document.body
    yield from _validate_reference_definitions(document)
    for line, raw_target, parse_error in _markdown_links(text):
        actual_line = document.body_start_line + line - 1
        if parse_error is not None:
            yield f"{document.path}:{actual_line}: {parse_error}"
            continue
        if raw_target is None:
            continue
        target, target_error = _link_target(raw_target)
        if target_error is not None:
            yield f"{document.path}:{actual_line}: {target_error}"
            continue
        if target is None:
            yield f"{document.path}:{actual_line}: local link has an empty destination"
            continue
        if target.startswith("//"):
            continue
        if target.startswith("/") or re.match(r"^[A-Za-z]:[\\/]", target):
            yield f"{document.path}:{actual_line}: link {target!r} must be relative"
            continue
        if target.startswith("#"):
            continue
        if re.match(r"^[A-Za-z][A-Za-z0-9+.-]*:", target):
            continue

        local_target = target.split("#", 1)[0]
        if not local_target:
            continue
        candidate = (document.path.parent / local_target).resolve(strict=False)
        root_resolved = root.resolve(strict=False)
        if not relative_to_root(candidate, root_resolved):
            yield f"{document.path}:{actual_line}: link {target!r} escapes the repository root"
        elif not candidate.is_file():
            yield f"{document.path}:{actual_line}: local link {target!r} does not exist"


def _local_authority_links(document: SkillDocument) -> set[tuple[Path, str]]:
    """Return canonical local destinations and their exact section fragments."""

    links: set[tuple[Path, str]] = set()
    for _, raw_target, parse_error in _markdown_links(document.body):
        if parse_error is not None or raw_target is None:
            continue
        target, target_error = _link_target(raw_target)
        if target_error is not None or target is None:
            continue
        if (target.startswith("//") or target.startswith("/") or
                re.match(r"^[A-Za-z]:[\\/]", target) or
                target.startswith("#") or
                re.match(r"^[A-Za-z][A-Za-z0-9+.-]*:", target)):
            continue
        local_target, _, fragment = target.partition("#")
        if local_target:
            links.add(((document.path.parent / local_target).resolve(strict=False), fragment))
    return links


def validate_required_authority_links(
        document: SkillDocument, root: Path) -> Iterator[str]:
    required = REQUIRED_AUTHORITY_LINKS.get(document.name, ())
    linked_sections = _local_authority_links(document)
    for relative_target in required:
        relative_path, _, fragment = relative_target.partition("#")
        target = (root / relative_path).resolve(strict=False)
        if (target, fragment) not in linked_sections:
            yield (
                f"{document.path}: required authoritative link to "
                f"{relative_target!r} is missing"
            )
