"""Install and observe the unpublished Homebrew formula on a disposable host."""

from __future__ import annotations

from pathlib import Path
import json
import os
import secrets
import shutil

from scripts.release_verification.executables import exercise_binary_identity
from scripts.release_verification.defaults import isolated_default_environment
from scripts.release_verification.defaults import observe_default_state
from scripts.release_verification.candidate_install.channels import CHANNEL_BREW
from scripts.release_verification.candidate_install.probe import BootstrapObservation
from scripts.release_verification.candidate_install.probe import BootstrapProbe
from scripts.release_verification.candidate_install.probe import BootstrapTarget
from scripts.release_verification.candidate_install.contract import CandidateInstallRequest
from scripts.release_verification.candidate_install.facts import InstallObservation
from scripts.release_verification.candidate_install.probe import require_formula_bootstrap
from scripts.release_verification.candidate_install.setup import CandidateSetup
from scripts.release_verification.candidate_install.shim import prepare_shim
from scripts.release_verification.candidate.inventory import ArtifactKind
from scripts.release_verification.installation import InstalledExecutables
from scripts.acceptance.evidence.source import MAX_OUTPUT, VerificationError, _bounded_file_bytes
from scripts.release_verification.installation import installed_executables
from scripts.release_verification.published.prefixes import HOMEBREW_FORMULA
from scripts.release_verification.published.environment import homebrew_environment
from scripts.release_verification.published.output import parse_single_line
from scripts.release_verification.published.formula import installed_layout
from scripts.release_verification.published.keg import keg_binaries
from scripts.release_verification.published.freshness import require_fresh
from scripts.release_verification.layout import ConsumerLayout
from scripts.release_verification.ports import ConsumerPorts
from scripts.release_verification.searchpath import tool_path
from scripts.release_verification.candidate_install.capabilities import STAGE, require_brew_host, _brew_commands
from scripts.release_verification.candidate_install.staging import _digest, _real_directory, _place_formula, _cache_target, _preseed


_INSTALL_TIMEOUT = 900


_TEST_TIMEOUT = 300


class _Brew:
    """One Brew session: its executable, environment, unique tap and receipt-recorded children."""

    def __init__(self, ports: ConsumerPorts, receipt: dict, layout: ConsumerLayout):
        brew = ports.which("brew")
        if brew is None:
            raise VerificationError("brew_unavailable", "locate-tools")
        base = layout.root / "brew"
        base.mkdir(mode=0o700)
        (base / "logs").mkdir(mode=0o700)
        self.ports, self.receipt, self.layout, self.base, self.brew = ports, receipt, layout, base, brew
        self.tap = f"dlcandidate-{secrets.token_hex(6)}/candidate"
        self.spec = f"{self.tap}/{HOMEBREW_FORMULA}"
        self.env = {
            **homebrew_environment(path=tool_path(ports, ("brew",)), home=str(layout.home),
                                   inherited=ports.inherited),
            "HOMEBREW_CACHE": str(layout.cache), "HOMEBREW_LOGS": str(base / "logs"),
        }

    def run(self, name: str, argv: list[str], *, capture: bool = False, timeout: int = 120) -> bytes:
        return self.ports.run(self.receipt, name, argv, self.env, capture=capture, timeout=timeout,
                              cwd=self.layout.cwd)

    def line(self, name: str, *arguments: str) -> str:
        return parse_single_line(self.run(name, [self.brew, *arguments], capture=True),
                                 code=f"{name}_invalid", stage=STAGE)


def _install(brew: _Brew, *, host_os: str, formula: Path, formula_sha256: str, archive: Path,
             archive_sha256: str) -> tuple[str, Path, Path]:
    """Fresh check, command inventory, unique tap, exact formula and its trust, preseeded cache, then install.

    Returns the prefix supported on the observed ``host_os``, the tap formula file and the
    preseeded cache file.
    """
    facts: dict[str, object] = {"tap": brew.tap, "spec": brew.spec}
    brew.receipt["candidate_brew"] = facts
    prefix = facts["prefix"] = require_fresh(brew.run, brew.brew, brew.tap, host_os=host_os)
    commands = _brew_commands(brew.run("candidate-brew-commands", [brew.brew, "commands", "--quiet"], capture=True))
    facts["trust"] = "pending" if "trust" in commands else "not-advertised"
    brew.run("candidate-brew-tap-new", [brew.brew, "tap-new", "--no-git", brew.tap])
    tap = _real_directory(Path(brew.line("candidate-brew-tap-repository", "--repository", brew.tap)),
                          "homebrew_tap_invalid")
    tapped = _place_formula(tap, formula, formula_sha256)
    facts["tap_formula"] = str(tapped)
    if facts["trust"] == "pending":
        # Only the exact formula just validated, in this session's private HOME; Brew owns the grant.
        brew.run("candidate-brew-trust", [brew.brew, "trust", "--formula", brew.spec])
        facts["trust"] = "formula"
    cache = _cache_target(brew.layout.cache, brew.line(
        "candidate-brew-cache-path", "--cache", "--build-from-source", "--formula", brew.spec))
    cache_facts = facts["cache"] = {"path": str(cache)}  # recorded before a refusal can raise
    cache_facts["state"] = _preseed(cache, archive, archive_sha256)
    brew.run("candidate-brew-install", [brew.brew, "install", "--build-from-source", "--formula", brew.spec],
             timeout=_INSTALL_TIMEOUT)
    return prefix, tapped, cache


def _require_distribution(libexec: Path, archive: Path, version: str, digest: str) -> None:
    """Require the original verified archive and an unambiguous offline activation descriptor."""
    code = "homebrew_release_invalid"
    expected = {"version": version, "archive": archive.name, "sha256": digest}
    data = _bounded_file_bytes(libexec / "delegate-release.json", MAX_OUTPUT, code)
    try:
        fields = json.loads(data.decode("utf-8"), object_pairs_hook=tuple)
        if not isinstance(fields, tuple) or len(fields) != len(expected) or dict(fields) != expected:
            raise VerificationError(code, STAGE)
    except (ValueError, RecursionError):
        raise VerificationError(code, STAGE) from None
    if _digest(libexec / archive.name, ArtifactKind.ARCHIVE, code) != digest:
        raise VerificationError(code, STAGE)


def _observe(brew: _Brew, request: CandidateInstallRequest, info: dict[str, str], prefix: str,
             archive_sha256: str,
             probe: BootstrapProbe, *, onboarding: bool = False
             ) -> tuple[InstalledExecutables, str, tuple[str, str, str], BootstrapObservation, dict[str, object] | None]:
    """Layout, selected keg paths, linked by-name delegate, exact libexec supervisors, default state, bootstrap."""
    version = request.package_version()
    try:
        document = json.loads(brew.run("candidate-brew-info", [brew.brew, "info", "--json=v2", "--formula", brew.spec],
                                       capture=True, timeout=60))
    except (UnicodeError, json.JSONDecodeError, RecursionError):
        raise VerificationError("homebrew_info_invalid", "homebrew-info") from None
    brew.receipt["candidate_brew"]["formula"] = installed_layout(document, version, brew.tap)
    paths = keg_binaries(Path(brew.line("candidate-brew-keg", "--prefix", brew.spec)))
    _require_distribution(paths["pueue"].parent, request.files.archive, version, archive_sha256)
    observed = installed_executables(paths)
    brew.receipt["binaries"] = {name: {"path": str(path)} for name, path in paths.items()}
    home = brew.base / "default-home"
    home.mkdir(mode=0o700)
    env, state_root = isolated_default_environment(directory=Path(prefix) / "bin", home=home, info=info)
    found = shutil.which("delegate", path=env["PATH"])
    if found is None or Path(found).resolve() != paths["delegate"]:
        raise VerificationError("brew_linked_delegate_mismatch", "resolve-delegate")

    def run(name: str, argv: list[str], *, capture: bool = False) -> bytes:
        return brew.ports.run(brew.receipt, name, argv, env, capture=capture, timeout=60, cwd=brew.layout.cwd)

    actual = exercise_binary_identity(
        run=run, executables={"delegate": "delegate", "pueue": str(paths["pueue"]), "pueued": str(paths["pueued"])},
        package_version=version, receipt=brew.receipt)
    default_state = observe_default_state(run=run, state_root=state_root, home=home, receipt=brew.receipt)
    setup_facts = None
    if onboarding:
        # Reuse the linked entry; only Delegate resolves its Homebrew libexec roles.
        shim = prepare_shim(brew.base, {})
        setup = CandidateSetup(request, brew.ports, brew.receipt, brew.layout, CHANNEL_BREW, brew.base,
                               Path(prefix) / "bin",
                               {**shim.environment(), "PATH": os.pathsep.join((
                                   str(shim.directory), str(Path(prefix) / "bin"),
                                   tool_path(brew.ports, ("npm", "node"))))}, select_directory=False)
        setup.fresh()
        setup_facts = setup.verify_repeat(paths["delegate"])
        if shim.requests():
            raise VerificationError("candidate_requests_unexpected", STAGE)
    # Invoke the linked bin. Its first dispatch must select the complete managed release.
    bootstrap = require_formula_bootstrap(probe(BootstrapTarget(
        command_directory=Path(prefix) / "bin", delegate=paths["delegate"],
        supervisor_directory=paths["pueue"].parent, binaries=observed,
        homebrew_version=version)), paths["delegate"], version)
    brew.run("candidate-brew-test", [brew.brew, "test", brew.spec], timeout=_TEST_TIMEOUT)
    return observed, actual, default_state, bootstrap, setup_facts


def observe_brew_install(request: CandidateInstallRequest, *, ports: ConsumerPorts, probe: BootstrapProbe,
                         receipt: dict, layout: ConsumerLayout, info: dict[str, str],
                         onboarding: bool = False) -> InstallObservation:
    """Install the candidate formula on a fresh supported Homebrew and return its observation.

    ``info`` is the caller's observed host platform; only an OS with a supported Homebrew
    prefix (macOS or Linux) is accepted, before any child. The default-state tuple proves only the
    default root and that status created nothing; a fresh status returns before any supervisor
    backend is selected. The bootstrap, run by ``probe`` after the keg layout and that status,
    is the evidence of the linked delegate's managed runner and supervisor selection, daemon startup
    and verified shutdown.
    """
    host_os = info.get("os", "")
    require_brew_host(host_os)
    formula, archive = request.files.formula, request.files.archive
    if formula is None:
        raise VerificationError("candidate_formula_missing", "validate-candidate")
    formula_sha256 = _digest(formula, ArtifactKind.HOMEBREW_FORMULA, "candidate_file_invalid")
    archive_sha256 = _digest(archive, ArtifactKind.ARCHIVE, "candidate_file_invalid")
    brew = _Brew(ports, receipt, layout)
    prefix, tapped, cache = _install(brew, host_os=host_os, formula=formula, formula_sha256=formula_sha256,
                                     archive=archive, archive_sha256=archive_sha256)
    binaries, version, default_state, bootstrap, setup_facts = _observe(
        brew, request, info, prefix, archive_sha256, probe, onboarding=onboarding)
    for path, kind, digest in ((formula, ArtifactKind.HOMEBREW_FORMULA, formula_sha256),
                               (tapped, ArtifactKind.HOMEBREW_FORMULA, formula_sha256),
                               (archive, ArtifactKind.ARCHIVE, archive_sha256),
                               (cache, ArtifactKind.ARCHIVE, archive_sha256)):
        if _digest(path, kind, "candidate_file_changed") != digest:
            raise VerificationError("candidate_file_changed", "verify-candidate")
    return InstallObservation(
        channel=CHANNEL_BREW, requests=(), binaries=binaries, skill_files=0,
        delegate_version=version, default_state=default_state, bootstrap=bootstrap,
        installer_sha256=formula_sha256, onboarding=setup_facts)
