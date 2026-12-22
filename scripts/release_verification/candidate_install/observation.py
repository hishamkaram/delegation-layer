"""Observe installed files, defaults, onboarding and bootstrap for shimmed channels."""

from __future__ import annotations

from scripts.release_verification.defaults import exercise_default_path
from scripts.release_verification.executables import inspect_binaries
from scripts.release_verification.candidate_install.channels import CHANNEL_NPM
from scripts.release_verification.candidate_install.probe import BootstrapTarget
from scripts.release_verification.candidate_install.facts import InstallObservation
from scripts.release_verification.candidate_install.probe import require_bootstrap
from scripts.release_verification.candidate_install.downloads import require_requests
from scripts.release_verification.installation import installed_executables
from scripts.release_verification.published.installed import observe_installed_skill
from scripts.release_verification.published.installed import require_installed_skill
from scripts.release_verification.published.binaries import require_exact_binaries
from scripts.release_verification.candidate_install.channel import _Channel
from scripts.release_verification.candidate_install.npm import _setup


def _observe(channel: _Channel) -> InstallObservation:
    """Bind served requests, installed binaries and skill files, then the default-path checks and turn."""
    requests = channel.shim.requests()
    require_requests(requests, channel.urls)
    selected = require_exact_binaries(channel.bin_dir, home=channel.layout.home,
                                      version=channel.request.package_version())
    scratch: dict = {"binaries": {}, "commands": channel.receipt["commands"]}
    paths = inspect_binaries(selected, scratch)
    installed = installed_executables(paths)
    skill_files = 0
    if channel.name == CHANNEL_NPM:
        skill_directory = (_setup(channel).home / ".claude" / "skills" / "agent-integration"
                           if channel.onboarding else channel.skill_dir)
        skill = observe_installed_skill(skill_directory)
        require_installed_skill(channel.request.skill_digests(), skill, "installed_skill_mismatch", "verify-skill")
        skill_files = len(skill.files)
    home = channel.base / "exercise-home"
    home.mkdir(mode=0o700)
    exercise_default_path(
        paths, channel.bin_dir, scratch, channel.request.package_version(), channel.info, home,
        cwd=channel.layout.cwd)
    state = scratch["default_path_observation"]
    onboarding = None
    if channel.onboarding:
        setup = _setup(channel)
        if channel.name != CHANNEL_NPM:
            setup.fresh()
        onboarding = setup.verify_repeat(paths["delegate"])
        require_requests(channel.shim.requests(), channel.urls)
    # The public PATH may contain stable links to one managed installation.
    expected = installed
    bootstrap = require_bootstrap(channel.probe(BootstrapTarget(
        command_directory=channel.bin_dir, delegate=paths["delegate"],
        supervisor_directory=selected, binaries=expected)), expected)
    return InstallObservation(
        channel=channel.name, requests=requests, binaries=installed,
        skill_files=skill_files, delegate_version=scratch["delegate_build_identity"]["version"],
        default_state=(state["state_before"], state["observed_state"], state["state_after"]),
        bootstrap=bootstrap, installer_sha256=channel.installer_sha256, onboarding=onboarding)
