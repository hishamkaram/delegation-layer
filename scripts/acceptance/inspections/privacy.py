"""Scan owned inspection output trees for the private sentinel."""

from __future__ import annotations

from pathlib import Path
from scripts.acceptance.evidence.validation import require


def no_secret_bytes(paths: list[Path], sentinel: bytes) -> None:
    """Scan only owned output trees; fixture input is deliberately outside them."""
    require(0 < len(sentinel) <= 4096, "invalid private sentinel length")
    overlap = len(sentinel) - 1
    for root in paths:
        require(not root.is_symlink(), "unexpected symlink in inspection output")
        if not root.exists():
            continue
        require(root.is_dir(), "inspection output root is not a directory")
        for path in root.rglob("*"):
            require(not path.is_symlink(), "unexpected symlink in inspection output")
            if path.is_file():
                with path.open("rb") as stream:
                    carry = b""
                    while block := stream.read(65536):
                        data = carry + block
                        require(sentinel not in data, "private native sentinel escaped capture")
                        carry = data[-overlap:] if overlap else b""
