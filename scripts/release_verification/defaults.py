"""Probe the default state root through an isolated installed command."""

from __future__ import annotations

from pathlib import Path
import json
import os
import shutil

from scripts.acceptance.evidence.source import command
from scripts.acceptance.evidence.source import VerificationError
from scripts.release_verification.searchpath import SYSTEM_PATH
from scripts.release_verification.executables import IdentityRun, exercise_binary_identity


# A fresh install leaves no default state behind: (before, observed, after).
EXPECTED_DEFAULT_STATE = ("absent", "not_initialized", "absent")


def isolated_default_environment(*, directory: Path, home: Path,
                                 info: dict[str, str]) -> tuple[dict[str, str], Path]:
    """Create the isolated configuration directories; return the allowlisted env and state root.

    PATH is ``directory`` then the canonical system directories, so commands resolve by name.
    """
    config = home / ".config"
    config.mkdir()
    if info["os"] == "Darwin":
        (home / "Library" / "Application Support").mkdir(parents=True)
    env = {"PATH": os.pathsep.join((str(directory), *SYSTEM_PATH)), "HOME": str(home),
           "XDG_CONFIG_HOME": str(config), "TMPDIR": str(home), "LANG": "C", "LC_ALL": "C"}
    base = home / "Library" / "Application Support" if info["os"] == "Darwin" else config
    return env, base / "delegation-layer"


def observe_default_state(*, run: IdentityRun, state_root: Path, home: Path,
                          receipt: dict) -> tuple[str, str, str]:
    """Observe by-name ``delegate supervisor status --json`` against the default state root.

    A fresh status returns before any supervisor backend is selected, so the tuple proves only
    the default root and that the command created nothing there.
    """
    before = "present" if state_root.exists() else "absent"
    argv = ["delegate", "supervisor", "status", "--json"]
    try:
        status = json.loads(run("delegate-default-supervisor-status", argv, capture=True))
        observed = status["supervisor_control"]["state"]
    except (UnicodeError, json.JSONDecodeError, KeyError, TypeError):
        raise VerificationError("default_path_observation_invalid", "observe-default-state") from None
    after = "present" if state_root.exists() else "absent"
    receipt["default_path_observation"] = {
        "path_source": "PATH", "command_name": "delegate-default-supervisor-status",
        "explicit_path_overrides": [],
        "isolated_home": str(home), "default_state_root": str(state_root),
        "state_before": before, "observed_state": observed, "state_after": after,
        "delegate_pueue_config_override": "unset",
    }
    if status.get("command") != "supervisor" or (before, observed, after) != EXPECTED_DEFAULT_STATE:
        raise VerificationError("default_path_observation_mismatch", "observe-default-state")
    return before, observed, after


def exercise_default_path(paths: dict[str, Path], directory: Path, receipt: dict,
                          package_version: str, info: dict[str, str], home: Path, *,
                          cwd: Path | None = None) -> None:
    env, state_root = isolated_default_environment(directory=directory, home=home, info=info)
    for name in ("delegate", "pueue", "pueued"):
        found = shutil.which(name, path=env["PATH"])
        if found is None or Path(found).resolve() != paths[name]:
            raise VerificationError("binary_path_mismatch", f"resolve-{name}")

    def run(name: str, argv: list[str], *, capture: bool = False) -> bytes:
        return command(receipt, name, argv, env, capture=capture, cwd=cwd)

    exercise_binary_identity(run=run, executables={name: name for name in ("delegate", "pueue", "pueued")},
                             package_version=package_version, receipt=receipt)
    observe_default_state(run=run, state_root=state_root, home=home, receipt=receipt)
