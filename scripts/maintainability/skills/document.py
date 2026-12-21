"""Read the repository metadata subset and retain source locations."""

from __future__ import annotations

from dataclasses import dataclass
import re
from pathlib import Path


NAME_RE = re.compile(r"^[a-z0-9]+(?:-[a-z0-9]+)*$")
FRONTMATTER_FIELD_RE = re.compile(r"^(name|description):[ \t]+(.*)$")
FRONTMATTER_END = "---"


@dataclass(frozen=True)
class SkillDocument:
    path: Path
    name: str
    description: str
    body: str
    body_start_line: int


def _unquote_scalar(raw: str) -> tuple[str | None, str | None]:
    """Decode the small scalar subset accepted by the metadata contract."""

    value = raw.strip()
    if not value:
        return None, "must be non-blank"
    if value.startswith('"'):
        if len(value) < 2 or not value.endswith('"'):
            return None, "has an unterminated double-quoted value"
        # The metadata contract does not need escape processing.  Reject it
        # rather than silently accepting a value unlike the documented format.
        inner = value[1:-1]
        if '"' in inner or "\\" in inner:
            return None, "uses unsupported escapes or embedded double quotes"
        return inner, None
    if value.startswith("'"):
        if len(value) < 2 or not value.endswith("'"):
            return None, "has an unterminated single-quoted value"
        inner = value[1:-1]
        if "'" in inner:
            return None, "uses an embedded single quote unsupported by this format"
        return inner, None
    # A colon followed by whitespace starts another YAML mapping entry.  The
    # simple unquoted form therefore rejects it and asks authors to quote it.
    if re.search(r":[ \t]", value):
        return None, "must be quoted when it contains ': '"
    # Keep plain values strings instead of accepting YAML's collection,
    # boolean, null, numeric, date, tag, or comment forms without a YAML
    # parser. Plain metadata is deliberately required to begin with a letter.
    if re.match(r"^[^A-Za-z]", value):
        return None, "must begin with an ASCII letter or be explicitly quoted"
    if re.search(r"(?:^|[ \t])#", value):
        return None, "must be quoted when it contains a YAML comment marker"
    if value.lower() in {"null", "true", "false", "yes", "no", "on", "off", "~"}:
        return None, "must be quoted when it resembles a YAML non-string scalar"
    return value, None


def parse_skill(path: Path) -> tuple[SkillDocument | None, list[str]]:
    """Parse one skill and return diagnostics suitable for a CLI user."""

    if path.is_symlink():
        return None, [f"{path}: SKILL.md must not be a symlink"]
    errors: list[str] = []
    try:
        text = path.read_text(encoding="utf-8")
    except (OSError, UnicodeError) as error:
        return None, [f"{path}: cannot read SKILL.md: {error}"]

    lines = text.splitlines()
    if not lines or lines[0] != "---":
        errors.append(f"{path}: frontmatter must start with --- on line 1")
        return None, errors

    closing: int | None = None
    for index in range(1, len(lines)):
        if lines[index] == FRONTMATTER_END:
            closing = index
            break
    if closing is None:
        errors.append(f"{path}: frontmatter is missing its closing ---")
        return None, errors

    fields: dict[str, str] = {}
    for index, line in enumerate(lines[1:closing], start=2):
        match = FRONTMATTER_FIELD_RE.fullmatch(line)
        if match is None:
            errors.append(
                f"{path}:{index}: metadata must be a single name: value or description: value line"
            )
            continue
        key, raw_value = match.groups()
        if key in fields:
            errors.append(f"{path}:{index}: duplicate metadata field {key!r}")
            continue
        value, value_error = _unquote_scalar(raw_value)
        if value is None or not value.strip():
            reason = value_error or "must be non-blank"
            errors.append(f"{path}:{index}: metadata field {key!r} {reason}")
            continue
        fields[key] = value

    for key in ("name", "description"):
        if key not in fields:
            errors.append(f"{path}: frontmatter is missing {key!r}")

    name = fields.get("name", "")
    description = fields.get("description", "")
    if name and (len(name) > 64 or NAME_RE.fullmatch(name) is None):
        errors.append(
            f"{path}: name {name!r} must be lowercase hyphenated text of at most 64 characters"
        )
    if name and name != path.parent.name:
        errors.append(
            f"{path}: name {name!r} must match its skill directory {path.parent.name!r}"
        )

    if errors:
        return None, errors
    return SkillDocument(
        path,
        name,
        description,
        "\n".join(lines[closing + 1 :]) + "\n",
        closing + 2,
    ), errors


def line_number(text: str, offset: int) -> int:
    return text.count("\n", 0, offset) + 1
