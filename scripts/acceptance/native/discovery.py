"""Composed native acceptance behavior: discovery."""

from __future__ import annotations
import os
import shutil
import stat
import time
from pathlib import Path
from scripts.acceptance.evidence.records import parse_json_output
from scripts.acceptance.evidence.records import status_jobs
from scripts.acceptance.evidence.validation import AcceptanceFailure
from scripts.acceptance.evidence.validation import require
from scripts.acceptance.native.constants import NATIVE_DISCOVERY_ENVIRONMENT
from scripts.acceptance.native.errors import BlockedFailure
from scripts.acceptance.native.errors import BlockReason
from scripts.acceptance.native import extensions
from scripts.acceptance.native.fixtures import bounded_text
from scripts.acceptance.processes.environment import inherited_environment
from scripts.acceptance.native.workspace import has_git_ancestor
from scripts.acceptance.native.workspace import workspace_snapshot
from scripts.acceptance.supervisor.binding import observed_pueue_version
from scripts.acceptance.supervisor.configuration import pueue_command
from scripts.acceptance.native.constants import CODEX_TIMEOUT_BASELINE_DIRECTORIES
from scripts.acceptance.native.constants import MAX_CONTROL_BYTES


def native_environment() -> dict[str, str]:
    environment = inherited_environment()
    environment.update((key, os.environ[key]) for key in NATIVE_DISCOVERY_ENVIRONMENT
                       if key in os.environ)
    return environment


def resolve_executable(value: str | None, default: Path, label: str) -> Path:
    candidate = Path(value) if value else default
    if not candidate.is_absolute():
        discovered = shutil.which(str(candidate))
        if discovered is None:
            raise BlockedFailure(f"{label} is not discoverable")
        candidate = Path(discovered)
    if not candidate.is_file() or not os.access(candidate, os.X_OK):
        raise BlockedFailure(f"{label} is unavailable or not executable")
    resolved = candidate.resolve(strict=True)
    if not resolved.is_file() or not os.access(resolved, os.X_OK):
        raise BlockedFailure(f"{label} resolved target is not executable")
    return resolved


def require_adjacent_runner(delegate: Path, runner: Path) -> None:
    """Require the runner a managed admission will select before any launch.

    With no explicit runner, Go selects the regular non-symlink sibling
    delegate-run of the canonical delegate executable
    (internal/supervisor/executable_selection.go managedRunnerFromExecutable,
    ResolveRunner). The supplied runner is only the expected fingerprint.
    """
    sibling = Path(os.path.realpath(delegate)).parent / "delegate-run"
    try:
        metadata = sibling.lstat()
    except OSError as error:
        raise BlockedFailure("managed delegate-run is not adjacent to delegate") from error
    if (not stat.S_ISREG(metadata.st_mode) or os.path.realpath(sibling) != str(sibling)
            or not os.access(sibling, os.X_OK) or sibling != Path(os.path.realpath(runner))):
        raise BlockedFailure("selected delegate-run is not the managed runner adjacent to delegate")


def require_discovery(name: str, selected: Path, environment: dict[str, str]) -> None:
    discovered = shutil.which(name, path=environment.get("PATH"))
    if discovered is None or Path(discovered).resolve() != selected:
        raise BlockedFailure(f"{name} discovery does not match the selected executable")


def _prepare_codex_workspace(owner) -> None:
    acceptance = owner
    if acceptance.provider not in {"codex:exec", "codex:review"}:
        return
    if acceptance.scenario == "non-git":
        require(not has_git_ancestor(acceptance.workspace),
                "non-Git acceptance workspace acquired a Git repository")
        return
    require(acceptance.git is not None, "Codex git prerequisite is unavailable")
    process = acceptance.processes.run(
        "codex-git-init",
        [acceptance.git, "init", "--quiet", "--initial-branch=main", acceptance.workspace],
        acceptance.workspace.parent,
        timeout=20,
    )
    require((acceptance.workspace / ".git").is_dir() and not (acceptance.workspace / ".git").is_symlink() and
            process.result.get("exit_code") == 0,
            "Codex disposable workspace is not a git repository")
    if acceptance.provider == "codex:exec" and acceptance.scenario in {"timeout-resume", "cancel-output"}:
        for name in CODEX_TIMEOUT_BASELINE_DIRECTORIES:
            (acceptance.workspace / name).mkdir(mode=0o700)
    if acceptance.provider == "codex:review":
        for key, value in (("user.email", "delegation-acceptance@example.invalid"),
                           ("user.name", "Delegation Acceptance")):
            configured = acceptance.processes.run(
                "codex-review-git-config-" + key.replace(".", "-"),
                [acceptance.git, "-C", acceptance.workspace, "config", key, value],
                acceptance.workspace.parent, timeout=20)
            require(configured.result.get("exit_code") == 0,
                    "Codex review workspace Git identity could not be configured")
        staged = acceptance.processes.run(
            "codex-review-git-add",
            [acceptance.git, "-C", acceptance.workspace, "add", "acceptance-marker.txt"],
            acceptance.workspace.parent, timeout=20)
        require(staged.result.get("exit_code") == 0,
                "Codex review workspace target could not be staged")
        committed = acceptance.processes.run(
            "codex-review-git-commit",
            [acceptance.git, "-C", acceptance.workspace, "commit", "--quiet", "-m", "baseline"],
            acceptance.workspace.parent, timeout=20)
        require(committed.result.get("exit_code") == 0,
                "Codex review workspace baseline could not be committed")
        require(acceptance.workspace_marker.is_file() and not acceptance.workspace_marker.is_symlink(),
                "Codex review marker is not a regular file")
        with acceptance.workspace_marker.open("wb") as stream:
            stream.write(acceptance.marker_bytes + b"review-change\n")
            stream.flush()
            os.fsync(stream.fileno())

def setup(owner) -> None:
    acceptance = owner
    acceptance._prepare_codex_workspace()
    extensions.prepare_native(acceptance)
    acceptance.require_authentication_prerequisite()
    pueue_version = acceptance.direct("pueue-version", pueue_command(acceptance.pueue, acceptance.config, "--version"), timeout=20)
    pueued_version = acceptance.direct("pueued-version", [acceptance.pueued, "-c", acceptance.config, "--version"], timeout=20)
    acceptance.pueue_version = observed_pueue_version(
        bounded_text(pueue_version.directory / "stdout", "pueue version output", MAX_CONTROL_BYTES), "pueue")
    acceptance.pueued_version = observed_pueue_version(
        bounded_text(pueued_version.directory / "stdout", "pueued version output", MAX_CONTROL_BYTES), "pueued")
    discovery = parse_json_output(
        acceptance.direct("discovery", [acceptance.delegate, "providers", "--json"], timeout=30), "provider discovery")
    providers = discovery.get("providers")
    if not (isinstance(providers, list)):
        raise AcceptanceFailure("compiled discovery has no provider list")
    selected = next((item for item in providers
                     if isinstance(item, dict) and item.get("id") == acceptance.provider), None)
    if not (isinstance(selected, dict)):
        raise AcceptanceFailure("selected provider is absent from compiled discovery")
    advertised = selected.get("supported_modes")
    if not (isinstance(advertised, list) and acceptance.mode in advertised):
        raise AcceptanceFailure(f"compiled discovery does not advertise {acceptance.provider} {acceptance.mode}")
    acceptance.daemon = acceptance.processes.start("pueued", [acceptance.pueued, "-c", acceptance.config], acceptance.base,
                                       on_spawned=acceptance._adopt_daemon)
    acceptance.ops.bind_supervisor(acceptance.config, acceptance.daemon)
    deadline = time.monotonic() + 30
    while True:
        remaining = deadline - time.monotonic()
        if remaining <= 0:
            break
        process = acceptance.ops.client("daemon-status", ["status", "--json"], expected={0, 1},
                                  timeout=min(20, remaining))
        if process.result.get("exit_code") == 0:
            status = status_jobs(process)
            if not status.get("tasks"):
                acceptance.workspace_baseline = workspace_snapshot(acceptance.workspace)
                return
        delay = min(0.2, max(0.0, deadline - time.monotonic()))
        if delay <= 0:
            break
        time.sleep(delay)
    raise AcceptanceFailure("private pueue readiness observation expired")

def require_authentication_prerequisite(owner) -> None:
    """Turn an explicit native signed-out status into a neutral live gate."""
    acceptance = owner
    arguments = acceptance.profile.get("authentication_status")
    if arguments is None:
        return
    if not (isinstance(arguments, tuple) and arguments and
            all(isinstance(value, str) and value for value in arguments)):
        raise AcceptanceFailure(f"{acceptance.provider} authentication status command is invalid")
    process = acceptance.direct(
        "provider-authentication-status", [acceptance.provider_executable, *arguments],
        expected={0, 1}, timeout=20)
    response = parse_json_output(process, f"{acceptance.provider} authentication status")
    logged_in = response.get("loggedIn")
    require(type(logged_in) is bool,
            f"{acceptance.provider} authentication status has no loggedIn boolean")
    if not logged_in:
        raise BlockedFailure(f"{acceptance.provider} authentication is unavailable",
                             reason=BlockReason.AUTH_UNAVAILABLE)
    require(process.result.get("exit_code") == 0,
            f"{acceptance.provider} authenticated status exited unsuccessfully")

def _adopt_daemon(owner, process: object) -> None:
    acceptance = owner
    require(acceptance.daemon is None, "private daemon handle was assigned twice")
    acceptance.daemon = process
