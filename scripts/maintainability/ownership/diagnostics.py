"""Report ownership failures with deterministic source coordinates."""

from dataclasses import dataclass
import ast
from pathlib import Path


@dataclass(frozen=True)
class Violation:
    path: Path
    line: int
    column: int
    kind: str
    message: str

    def __str__(self) -> str:
        return f"{self.path}:{self.line}:{self.column}: {self.kind}: {self.message}"


def violation(path: Path, node: ast.AST, kind: str, message: str) -> Violation:
    return Violation(path, getattr(node, "lineno", 0),
                     getattr(node, "col_offset", 0) + 1, kind, message)
