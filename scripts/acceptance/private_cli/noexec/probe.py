"""Compare the identical finite script in the state and execution directories."""

from pathlib import Path

from scripts.acceptance.private_cli.errors import AcceptanceBlocked
from scripts.acceptance.processes.control.contracts import BoundedCommandError
from scripts.acceptance.processes.control.contracts import CommandFailure
from scripts.acceptance.processes.control.run import run_bounded_command


EXECUTION_PROBE_NAME = ".execution-probe"
EXECUTION_PROBE_SCRIPT = "#!/bin/sh\nexit 0\n"
EXECUTION_PROBE_ENVIRONMENT = {"PATH": "/usr/bin:/bin"}
EXECUTION_PROBE_TIMEOUT_SECONDS = 10


def require_execution_refused(noexec_directory, execution_directory):
    """Block unless an identical script runs in the execution directory and is refused in the other."""
    if _probe_execution(Path(execution_directory)) != "executed":
        raise AcceptanceBlocked("execution-probe-unavailable")
    outcome = _probe_execution(Path(noexec_directory))
    if outcome == "executed":
        raise AcceptanceBlocked("noexec-state-parent-executable")
    if outcome != "refused":
        raise AcceptanceBlocked("noexec-state-probe-inconclusive")
    return {"control": "executed", "state_container": "execution-refused"}


def _probe_execution(directory):
    probe = directory / EXECUTION_PROBE_NAME
    try:
        probe.write_text(EXECUTION_PROBE_SCRIPT)
        probe.chmod(0o700)
    except OSError as error:
        raise AcceptanceBlocked("execution-probe-unavailable") from error
    try:
        result = run_bounded_command(
            [str(probe)], EXECUTION_PROBE_ENVIRONMENT, max_output=0, timeout=EXECUTION_PROBE_TIMEOUT_SECONDS
        )
    except BoundedCommandError as error:
        # The interpreter and script bytes are identical in the control run, so a refused
        # start is attributable to the filesystem holding the probe.
        return "refused" if error.reason is CommandFailure.START_FAILED else "inconclusive"
    finally:
        probe.unlink()
    return "executed" if result.exit_code == 0 else "inconclusive"
