"""Install an offline package and prepare its onboarding environment."""

from __future__ import annotations

import os

from scripts.release_verification.candidate_install.package import package_command_args
from scripts.release_verification.candidate_install.setup import CandidateSetup
from scripts.acceptance.evidence.source import VerificationError
from scripts.release_verification.published.environment import npm_environment
from scripts.release_verification.searchpath import tool_path
from scripts.release_verification.candidate_install.channel import _Channel


def _npm_environment(channel: _Channel) -> dict[str, str]:
    layout = channel.layout
    path = os.pathsep.join([str(channel.shim.directory), tool_path(channel.ports, ("npm", "node"))])
    return {
        **npm_environment(
            path=path, home=str(layout.home), cache=str(layout.cache),
            user_npmrc=str(layout.user_npmrc), global_npmrc=str(layout.global_npmrc),
            inherited=channel.ports.inherited),
        "npm_config_offline": "true", **channel.shim.environment(),
    }


def _setup(channel: _Channel) -> CandidateSetup:
    return CandidateSetup(channel.request, channel.ports, channel.receipt, channel.layout, channel.name,
                          channel.base, channel.bin_dir,
                          {**channel.shim.environment(), "PATH": _npm_environment(channel)["PATH"]})


def _install_npm(channel: _Channel) -> None:
    if channel.onboarding:
        _setup(channel).fresh()
        return
    npm = channel.ports.which("npm")
    if npm is None:
        raise VerificationError("npm_unavailable", "locate-tools")
    env = _npm_environment(channel)
    package = channel.request.files.package
    if package is None:
        raise VerificationError("candidate_package_missing", "verify-package")
    install_cli = ["install-cli", "--version", channel.request.tag, "--install-dir", str(channel.bin_dir)]
    channel.run("install-cli", [npm, *package_command_args(package, install_cli)], env, timeout=600)
    channel.run("skill", [npm, *package_command_args(package, ["--target", str(channel.skill_dir)])],
                env, timeout=180)
