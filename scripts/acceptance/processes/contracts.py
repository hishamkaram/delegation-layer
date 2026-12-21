"""Consumer-owned capture protocol for the process lifecycle."""

from __future__ import annotations

from dataclasses import dataclass
from typing import BinaryIO, Protocol


class OutputCapture(Protocol):
    """Bounded stdout capture owned by the shared process lifecycle."""

    writer: BinaryIO
    eof: bool
    error: str | None

    def drain(self) -> None:
        ...

    def sanitized(self, code: int) -> bytes:
        ...

    def close(self) -> None:
        ...


@dataclass(frozen=True, kw_only=True)
class BorrowedInput:
    """Caller-owned read pipe, kept stable until Start returns or raises.

    The caller owns writes, EOF and descriptor closure. The process owner only
    borrows this descriptor for child stdin; it never mutates or closes it.
    """

    input_fd: int


@dataclass(frozen=True)
class TerminalIO:
    """Borrowed terminal descriptors; the caller keeps them through exact Wait.

    stderr retains the ordinary separate process capture. This port changes
    stdio only, never process/session ownership, signals or cleanup authority.
    """

    input_fd: int
    output_fd: int
