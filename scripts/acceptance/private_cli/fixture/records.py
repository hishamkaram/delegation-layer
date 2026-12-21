"""Immutable installed fixture paths and initial private-supervisor observations."""

from dataclasses import dataclass
from pathlib import Path


@dataclass(frozen=True)
class FixtureInstallation:
    delegate_binary: Path
    runner_binary: Path
    upgraded_delegate_binary: Path
    upgraded_runner_binary: Path
    pueue_binary: Path
    pueued_binary: Path
    workspace: Path
    provider_bin: Path
    brief: Path
    upgraded_install: Path
    old_daemon_marker: Path
    upgraded_daemon_marker: Path
    state: Path
    waiter_directory: Path
    lease_nonce: str
    packaged_sources: tuple[tuple[str, Path], ...] = ()
    source_root: Path | None = None


@dataclass(frozen=True)
class InitialObservation:
    dispatch: dict[str, object]
    task_id: str
    initial_pair_directory: Path | None
    initial_daemon: Path
    identity_path: Path
    daemon_identity: bytes
    upgraded_daemon: Path
    packaged_evidence: dict[str, object]
    inspection_group: str
    inspection_prefix: str
    models_args: list[str]


def fixture_installation_paths(old_bin, upgraded_bin, old_libexec, upgraded_libexec):
    """Derive receipt roles from the fixture's selected installation directories."""
    return {
        "delegate": old_bin / "delegate", "delegate-run": old_bin / "delegate-run",
        "upgraded-delegate": upgraded_bin / "delegate", "upgraded-delegate-run": upgraded_bin / "delegate-run",
        "old-pueue": old_libexec / "pueue", "old-pueued": old_libexec / "pueued",
        "upgraded-pueue": upgraded_libexec / "pueue", "upgraded-pueued": upgraded_libexec / "pueued",
    }
