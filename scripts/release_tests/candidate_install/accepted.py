"""Expected installed-bootstrap observations for offline fixtures."""

from __future__ import annotations

from pathlib import Path

from scripts.release_verification.candidate_install.probe import BOOTSTRAP_OUTCOME
from scripts.release_verification.candidate_install.probe import BOOTSTRAP_SHUTDOWN
from scripts.release_verification.candidate_install.probe import BOOTSTRAP_TERMINATION_CAUSE
from scripts.release_verification.candidate_install.probe import BOOTSTRAP_WORKER_RESULT
from scripts.release_verification.candidate_install.probe import BootstrapObservation
from scripts.release_verification.installation import InstalledExecutables


NATIVE_BINARIES = InstalledExecutables(*(Path("/candidate") / name for name in ("delegate", "delegate-run", "pueue", "pueued")))


BOOTSTRAP_ROOT_ID = "1" * 32


BOOTSTRAP_TASK_ID = "2" * 32


def bootstrap(binaries: InstalledExecutables = NATIVE_BINARIES) -> BootstrapObservation:
    """The closed installed fixture turn an accepted install of ``binaries`` records."""
    return BootstrapObservation(
        root_id=BOOTSTRAP_ROOT_ID, task_id=BOOTSTRAP_TASK_ID, binaries=binaries, outcome=BOOTSTRAP_OUTCOME,
        worker_result=BOOTSTRAP_WORKER_RESULT, termination_cause=BOOTSTRAP_TERMINATION_CAUSE, scope_empty=True,
        shutdown=BOOTSTRAP_SHUTDOWN)
