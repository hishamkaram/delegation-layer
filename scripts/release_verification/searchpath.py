"""Limit child command search to resolved tools and known system paths."""

from __future__ import annotations

from pathlib import Path
import os

from scripts.acceptance.evidence.source import VerificationError
from scripts.release_verification.ports import ConsumerPorts


SYSTEM_PATH = ("/usr/bin", "/bin", "/usr/sbin", "/sbin")


def tool_path(ports: ConsumerPorts, names: tuple[str, ...]) -> str:
    """Search path made only of the resolved tools' directories and system directories."""
    directories: list[str] = []
    for name in names:
        found = ports.which(name)
        if found is None:
            raise VerificationError(f"{name}_unavailable", "locate-tools")
        parent = str(Path(found).parent)
        if parent not in directories:
            directories.append(parent)
    return os.pathsep.join([*directories, *SYSTEM_PATH])
