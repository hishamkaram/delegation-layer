"""Shared bounded command execution and tool resolution ports."""

from __future__ import annotations

from collections.abc import Callable, Mapping
from dataclasses import dataclass, field
from pathlib import Path
import os
import shutil
from typing import Protocol

from scripts.acceptance.evidence.source import command


class ConsumerRun(Protocol):
    def __call__(self, receipt: dict, name: str, argv: list[str], env: dict[str, str], *,
                 capture: bool = False, capture_stderr: bool = False, timeout: float = 30,
                 cwd: Path | None = None) -> bytes: ...


@dataclass(frozen=True)
class ConsumerPorts:
    """Everything the channel verifiers may touch outside the private workspace.

    run is scripts.acceptance.evidence.source.command (receipt-recording, bounded,
    keyword cwd); tests replace it, production never constructs another child owner
    for these ports. The candidate install observers also call the caller's
    BootstrapProbe, whose fixture children run through the private CLI's
    identity-pinned file capture instead; that capture is neither this run port
    nor bounded-output.
    """

    run: ConsumerRun
    which: Callable[[str], str | None]
    inherited: Mapping[str, str] = field(default_factory=dict)


def default_ports() -> ConsumerPorts:
    return ConsumerPorts(run=command, which=shutil.which, inherited=dict(os.environ))
