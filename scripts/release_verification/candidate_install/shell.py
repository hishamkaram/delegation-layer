"""Install from the committed shell installer using the local shim."""

from __future__ import annotations

import os

from scripts.acceptance.evidence.source import VerificationError
from scripts.release_verification.searchpath import SYSTEM_PATH
from scripts.release_verification.candidate_install.channel import _Channel


def _shell_environment(channel: _Channel) -> dict[str, str]:
    home = str(channel.layout.home)
    return {
        "PATH": os.pathsep.join([str(channel.shim.directory), *SYSTEM_PATH]),
        "HOME": home, "TMPDIR": home, "LANG": "C", "LC_ALL": "C",
        "DELEGATION_LAYER_VERSION": channel.request.tag,
        "DELEGATION_LAYER_INSTALL_DIR": str(channel.bin_dir),
        **channel.shim.environment(),
    }


def _install_shell(channel: _Channel) -> None:
    shell = channel.ports.which("sh")
    if shell is None:
        raise VerificationError("sh_unavailable", "locate-tools")
    channel.run("install", [shell, str(channel.request.installer)], _shell_environment(channel), timeout=300)
