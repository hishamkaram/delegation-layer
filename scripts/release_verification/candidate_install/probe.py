"""Required bootstrap evidence for each installed channel."""

from __future__ import annotations

from dataclasses import dataclass
from pathlib import Path
import re
from typing import Protocol

from scripts.acceptance.evidence.source import text
from scripts.release_verification.installation import InstalledExecutables
from scripts.acceptance.evidence.source import VerificationError
from scripts.release_verification.candidate_install.contract import STAGE


# The only facts of one installed bootstrap turn that install acceptance admits.
BOOTSTRAP_OUTCOME = "committed"


BOOTSTRAP_WORKER_RESULT = "success"


BOOTSTRAP_TERMINATION_CAUSE = "completed"


BOOTSTRAP_SHUTDOWN = "daemon-exited-endpoint-closed"


# Root and task identities are opaque to this contract; only their shape is checked.
_BOOTSTRAP_ID_RE = re.compile(r"[0-9a-f]{32}")


@dataclass(frozen=True)
class BootstrapTarget:
    """The installed layout one bootstrap probe exercises, after the channel's archive and layout were verified.

    ``command_directory`` is the only installed directory on the probe's PATH and
    ``delegate`` the installed entry that ``delegate`` must resolve to there.
    ``supervisor_directory`` holds the supervisor pair the installation ships: the
    selected release for an archive install, the keg's libexec for Homebrew,
    which never joins PATH. Homebrew activates the original archive under the
    probe's own HOME on the first dispatch.
    """

    command_directory: Path
    delegate: Path
    supervisor_directory: Path
    binaries: InstalledExecutables
    homebrew_version: str | None = None


@dataclass(frozen=True)
class BootstrapObservation:
    """Compact facts of one fixture task run through an installed default path.

    ``root_id`` and ``task_id`` are the identities that admission, status, collection
    and the task's own managed lifetime closure all reported. ``binaries`` are the
    observed installed paths of the executed delegate, the runner the task recorded and the
    supervisor pair its state root selected. The remaining fields are the collected
    verdict, the task's worker Wait result, its termination cause and empty scope, and
    the verified daemon exit with endpoint closure.
    """

    root_id: str
    task_id: str
    binaries: InstalledExecutables
    outcome: str
    worker_result: str
    termination_cause: str
    scope_empty: bool
    shutdown: str

    def __post_init__(self) -> None:
        if (not isinstance(self.binaries, InstalledExecutables) or type(self.scope_empty) is not bool
                or not all(isinstance(value, str) for value in (
                    self.outcome, self.worker_result, self.termination_cause, self.shutdown))):
            raise VerificationError("install_bootstrap_invalid", STAGE)
        text(self.root_id, _BOOTSTRAP_ID_RE, STAGE)
        text(self.task_id, _BOOTSTRAP_ID_RE, STAGE)

    def to_record(self) -> dict[str, object]:
        return {
            "root_id": self.root_id, "task_id": self.task_id, "binaries": self.binaries.to_record(),
            "outcome": self.outcome, "worker_result": self.worker_result,
            "termination_cause": self.termination_cause, "scope_empty": self.scope_empty,
            "shutdown": self.shutdown,
        }


class BootstrapProbe(Protocol):
    """The consumer-owned port that runs one installed default fixture turn.

    It returns only after the task's closure and the daemon's shutdown were verified
    and raises VerificationError otherwise. The supplier owns every resource it
    creates and decides their retention; the consumer only supplies the target.
    """

    def __call__(self, target: BootstrapTarget) -> BootstrapObservation: ...


def require_bootstrap(observation: object, binaries: InstalledExecutables) -> BootstrapObservation:
    """Accept only a committed, closed and shut-down turn of exactly ``binaries``."""
    if (not isinstance(observation, BootstrapObservation) or observation.binaries != binaries
            or (observation.outcome, observation.worker_result, observation.termination_cause,
                observation.scope_empty, observation.shutdown) != (
                    BOOTSTRAP_OUTCOME, BOOTSTRAP_WORKER_RESULT, BOOTSTRAP_TERMINATION_CAUSE, True,
                    BOOTSTRAP_SHUTDOWN)):
        raise VerificationError("install_bootstrap_mismatch", STAGE)
    return observation


def require_formula_bootstrap(observation: object, delegate: Path, version: str) -> BootstrapObservation:
    """Require the verified linked entry and one managed runtime for all other roles.

    The probe checks its own HOME and live selection before disposal. Validate
    the returned shape and exact version as well, without trusting a PATH pair.
    """
    if not isinstance(observation, BootstrapObservation):
        raise VerificationError("install_bootstrap_mismatch", STAGE)
    directory = observation.binaries.delegate_run.parent
    suffix = Path(".local/share/delegation-layer/installations/homebrew/releases")
    if (directory.parent.parts[-len(suffix.parts):] != suffix.parts
            or not directory.name.startswith(version + "-") or not directory.name.removeprefix(version + "-")):
        raise VerificationError("install_bootstrap_mismatch", STAGE)
    expected = InstalledExecutables(delegate, directory / "delegate-run", directory / "pueue", directory / "pueued")
    return require_bootstrap(observation, expected)
