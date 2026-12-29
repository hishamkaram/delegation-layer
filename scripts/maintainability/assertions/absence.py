"""Find absence assertions that a random temporary name can break.

``tempfile`` builds names from lowercase letters, digits and underscores. A test
that searches a whole serialized value for a word of that alphabet fails on the
day the host names a directory ``tmpraww_ij2``. Every extra letter makes that
about forty times rarer, so only words of up to four characters are refused.

The rule reads a literal word and a serializing call in one assertion. It does
not follow variables: a word or text that arrives through a name is not judged.
"""

import ast
from dataclasses import dataclass
import re


RANDOM_NAME_WORD = re.compile(r"[a-z0-9_]{1,4}")
SERIALIZING_FUNCTIONS = frozenset({"str", "repr"})
SERIALIZING_METHODS = frozenset({"dumps", "read_text", "read_bytes", "decode", "getvalue"})
CASE_METHODS = frozenset({"lower", "casefold"})


@dataclass(frozen=True)
class FragileAbsence:
    line: int
    word: str


def fragile_absences(source: str) -> tuple[FragileAbsence, ...]:
    found = []
    for node in ast.walk(ast.parse(source)):
        if (isinstance(node, ast.Call) and isinstance(node.func, ast.Attribute)
                and node.func.attr == "assertNotIn" and len(node.args) >= 2):
            word = _literal_text(node.args[0])
            if RANDOM_NAME_WORD.fullmatch(word) and _serializes(node.args[1]):
                found.append(FragileAbsence(node.lineno, word))
    return tuple(sorted(found, key=lambda absence: absence.line))


def _literal_text(node: ast.expr) -> str:
    if not isinstance(node, ast.Constant):
        return ""
    if isinstance(node.value, bytes):
        return node.value.decode("latin-1")
    return node.value if isinstance(node.value, str) else ""


def _serializes(node: ast.expr) -> bool:
    if not isinstance(node, ast.Call):
        return False
    if isinstance(node.func, ast.Name):
        return node.func.id in SERIALIZING_FUNCTIONS
    if not isinstance(node.func, ast.Attribute):
        return False
    if node.func.attr in CASE_METHODS:
        return _serializes(node.func.value)
    return node.func.attr in SERIALIZING_METHODS
