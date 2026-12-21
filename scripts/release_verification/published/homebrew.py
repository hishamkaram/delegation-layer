"""Install and exercise a published Homebrew formula."""

from __future__ import annotations

from pathlib import Path
import json

from scripts.release_verification.executables import exercise_binary_identity
from scripts.release_verification.installation import InstalledExecutables
from scripts.release_verification.installation import installed_executables
from scripts.acceptance.evidence.source import VerificationError
from scripts.release_verification.published.contract import ArchiveFacts
from scripts.release_verification.published.prefixes import HOMEBREW_FORMULA
from scripts.release_verification.published.environment import homebrew_environment
from scripts.release_verification.published.output import parse_single_line
from scripts.release_verification.published.facts import record_fact
from scripts.release_verification.layout import ConsumerLayout
from scripts.release_verification.ports import ConsumerPorts
from scripts.release_verification.searchpath import tool_path
from scripts.release_verification.published.freshness import require_fresh
from scripts.release_verification.published.formula import installed_layout
from scripts.release_verification.published.keg import keg_binaries


def verify_homebrew_consumer(
        *, ports: ConsumerPorts, receipt: dict, archive: ArchiveFacts, layout: ConsumerLayout,
        info: dict[str, str], repo: str) -> InstalledExecutables:
    """Install the published formula on a fresh macOS Homebrew and compare its four binaries."""
    if info["os"] != "Darwin":
        raise VerificationError("homebrew_requires_macos", "homebrew-observe")
    brew = ports.which("brew")
    if brew is None:
        raise VerificationError("brew_unavailable", "locate-tools")
    env = homebrew_environment(
        path=tool_path(ports, ("brew",)), home=str(layout.home), inherited=ports.inherited)
    tap = f"{repo.split('/')[0].lower()}/tap"
    spec = f"{tap}/{HOMEBREW_FORMULA}"

    def run(name: str, argv: list[str], *, capture: bool = False, timeout: int = 120) -> bytes:
        return ports.run(receipt, name, argv, env, capture=capture, timeout=timeout, cwd=layout.cwd)

    record_fact(receipt, "homebrew_prefix", require_fresh(run, brew, tap, host_os=info["os"]))
    run("homebrew-install", [brew, "install", "--formula", spec], timeout=900)
    record_fact(receipt, "homebrew_install", "completed-and-retained")
    try:
        formula = json.loads(run("homebrew-info", [brew, "info", "--json=v2", "--formula", spec],
                                 capture=True, timeout=60))
    except (UnicodeError, json.JSONDecodeError, RecursionError):
        raise VerificationError("homebrew_info_invalid", "homebrew-info") from None
    record_fact(receipt, "homebrew_formula", installed_layout(formula, archive.package_version, tap))
    keg = Path(parse_single_line(run("homebrew-keg", [brew, "--prefix", spec], capture=True, timeout=30),
                                 code="homebrew_keg_invalid", stage="homebrew-observe"))
    paths = keg_binaries(keg)
    observed = installed_executables(paths)
    receipt["binaries"] = {name: {"path": str(path)} for name, path in paths.items()}
    _exercise(run, paths, archive.package_version, receipt)
    return observed


def _exercise(run, paths: dict[str, Path], version: str, receipt: dict) -> None:
    exercise_binary_identity(run=run, executables={name: str(paths[name]) for name in ("delegate", "pueue", "pueued")},
                             package_version=version, receipt=receipt)
