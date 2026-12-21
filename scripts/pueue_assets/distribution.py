"""Own the supported Pueue archive identities, sizes and host selection."""

from __future__ import annotations

from collections.abc import Mapping
import platform
from types import MappingProxyType


RELEASE_URL = "https://github.com/hishamkaram/delegation-layer/releases/download/v0.3.1"
# Whole compressed distribution archives, not hashes of executable members.
ARCHIVE_PINS: Mapping[tuple[str, str], str] = MappingProxyType({
    ("darwin", "amd64"): "7e8bb4604e2891f604974a11592276c73f3690caa99e43fecca6416a3bf16282",
    ("darwin", "arm64"): "43f3be5957b4df05550e7e0ebb6dec971ae78c027204fbbf2fb8f0444ee6326b",
    ("linux", "amd64"): "a779a3fb89382ef9c695d6110878770d2709f34c78215465e08d6ab9e3af17ef",
    ("linux", "arm64"): "a1553e95f67aec07d50fa9f2b2a1c54188fa4518be6aeeef429596d912588475",
})
PAIR = ("pueue", "pueued")
MEMBERS = frozenset((*PAIR, "delegate", "delegate-run"))
MIB = 1024 * 1024
# Observed v0.3.1 maxima: 34,750,543 compressed; <66MB expanded;
# selected member 5,872,616; other member 27,161,408 bytes; four flat files.
MAX_ARCHIVE = 40 * MIB
MAX_TAR = 80 * MIB
MAX_SELECTED = 8 * MIB
MAX_OTHER = 32 * MIB
CHUNK = 128 * 1024


class InstallError(Exception):
    """An archive or destination could not be safely installed."""


def archive_name(system: str, architecture: str) -> str:
    if (system, architecture) not in ARCHIVE_PINS:
        raise InstallError(f"unsupported Pueue platform: {system}/{architecture}")
    return f"delegation-layer_0.3.1_{system.title()}_{architecture}.tar.gz"


def host_platform() -> tuple[str, str]:
    system = platform.system().lower()
    machine = platform.machine().lower()
    architecture = {"x86_64": "amd64", "amd64": "amd64", "arm64": "arm64", "aarch64": "arm64"}.get(machine, machine)
    if (system, architecture) not in ARCHIVE_PINS:
        raise InstallError(f"unsupported Pueue host: {system}/{machine}")
    return system, architecture
