"""Own one installed bootstrap turn, its private supervisor ledger and terminal facts."""

from __future__ import annotations

from pathlib import Path
import os
import secrets
import shutil

from scripts.acceptance.directories.journal import directory_identity_record
from scripts.acceptance.directories.operations import DirectoryOwner
from scripts.acceptance.directories.operations import OwnedDirectory
from scripts.acceptance.private_cli.fixture.pi import install_pi_fixture
from scripts.acceptance.private_cli.leases.disposal import DisposalLeases
from scripts.acceptance.private_cli.fixture.lifetime import SupervisorCleanup
from scripts.acceptance.private_cli.packaged_defaults import INSTALLED_BINARIES
from scripts.acceptance.private_cli.packaged_defaults import InstalledBootstrap
from scripts.acceptance.private_cli.packaged_defaults import InstalledDefaults
from scripts.acceptance.private_cli.packaged_defaults import isolated_default_state_path
from scripts.acceptance.private_cli.packaged_defaults import prove_installed_default_bootstrap
from scripts.acceptance.private_cli.supervisor import private_shutdown_evidence
from scripts.acceptance.private_cli.supervisor import shutdown_pending_private_supervisor
from scripts.acceptance.private_cli.supervisor import terminal_cleanup_evidence
from scripts.release_verification.candidate_install.probe import BOOTSTRAP_SHUTDOWN
from scripts.release_verification.candidate_install.probe import BootstrapObservation
from scripts.release_verification.candidate_install.probe import BootstrapTarget
from scripts.release_verification.installation import InstalledExecutables
from scripts.release_verification.executables import inspect_binaries
from scripts.acceptance.evidence.source import VerificationError
from scripts.release_verification.candidate_install.fault import STAGE, _fault
from scripts.release_verification.candidate_install.disposal import _dispose
from scripts.release_verification.candidate_install.stall import _control_timeout, _stall_snapshot


# The fixture's finite branch answers any prompt without its wait marker.
BRIEF = "Reply with one short acknowledgement for the installed bootstrap check.\n"


# Kept as short as the private CLI acceptance roots: on Darwin the default state root below
# HOME adds 59 characters before the generated short endpoint must fit in 103.
ROOT_PREFIX = ".dl-i"


class InstalledBootstrapProbe:
    """One invocation's BootstrapProbe; ``receipt`` and ``locations`` are the proof gate's own.

    ``parent`` must be a short, symlink-free directory: the isolated HOME below it must
    leave room for the default state root's private supervisor endpoint.
    """

    def __init__(self, *, receipt: dict, locations: dict[str, Path], parent: Path, cpu_guard: bool = True):
        self.receipt = receipt
        self.locations = locations
        self.parent = parent
        self.cpu_guard = cpu_guard

    def __call__(self, target: BootstrapTarget) -> BootstrapObservation:
        owner = DirectoryOwner()
        disposal = DisposalLeases()
        root = self.parent / f"{ROOT_PREFIX}{secrets.token_hex(4)}"
        # The intent is recorded before the fallible creation; it grants no authority.
        facts: dict[str, object] = {
            "status": "partial", "parent": str(self.parent), "root": str(root),
            "admission_guards": {"cpu": "enabled" if self.cpu_guard else "disabled-by-caller", "memory": "enabled"},
        }
        self.receipt["candidate_install"]["bootstrap"] = facts
        self.locations["bootstrap_root"] = root
        ledger: list[SupervisorCleanup] = []
        token = None
        capture = None
        observation = None
        managed_roots: tuple[tuple[Path, tuple[str, ...]], ...] = ()
        try:
            try:
                token = owner.create("candidate bootstrap root", root, self.parent)
                facts["root_identity"] = directory_identity_record(token)
                capture = owner.create("candidate bootstrap captures", root / "c", root)
                state, closed = _run(owner, capture, root=root, target=target, ledger=ledger, facts=facts,
                                     disposal=disposal, cpu_guard=self.cpu_guard)
                observation = _observation(closed)
                managed_roots = ((state, (closed.task_id,)),)
            except Exception as primary:
                refusal = _retained_failure(primary, capture=capture, ledger=ledger, facts=facts,
                                            disposal=disposal)
                if refusal is None:
                    raise
                raise refusal from primary
            except BaseException:
                # No shutdown is attempted for an interruption; every pending supervisor stays recorded.
                facts["status"] = "interrupted"
                _publish_unresolved(ledger, facts)
                raise
        finally:
            _dispose(owner, token, disposal=disposal, managed_roots=managed_roots,
                     verified=observation is not None, facts=facts)
        facts.update({"status": "verified", "root_id": observation.root_id, "task_id": observation.task_id})
        return observation


def _observation(result: InstalledBootstrap) -> BootstrapObservation:
    return BootstrapObservation(
        root_id=result.root_id, task_id=result.task_id,
        binaries=InstalledExecutables(delegate=result.delegate, delegate_run=result.runner,
                                       pueue=result.client, pueued=result.daemon),
        outcome=result.outcome, worker_result=result.worker_result,
        termination_cause=result.termination_cause, scope_empty=result.scope_empty,
        shutdown=BOOTSTRAP_SHUTDOWN)


def _run(owner: DirectoryOwner, capture: OwnedDirectory, *, root: Path, target: BootstrapTarget,
         ledger: list[SupervisorCleanup], facts: dict[str, object],
         disposal: DisposalLeases, cpu_guard: bool) -> tuple[Path, InstalledBootstrap]:
    """Run the shared core for one installed root; return its state root with the closed turn."""
    home, providers, workspace, responses = (
        owner.create(label, root / name, root).directory for label, name in (
            ("candidate bootstrap home", "h"), ("candidate bootstrap providers", "p"),
            ("candidate bootstrap workspace", "w"), ("candidate bootstrap responses", "r")))
    install_pi_fixture(providers, root / "fixture-gate", root / "fixture-waiters", secrets.token_hex(8))
    brief = root / "brief.md"
    brief.write_text(BRIEF, encoding="utf-8")
    env = {"HOME": str(home), "PATH": os.pathsep.join((str(target.command_directory), str(providers))),
           "LANG": "C.UTF-8", "LC_ALL": "C.UTF-8"}
    found = shutil.which("delegate", path=env["PATH"])
    facts.update({"path": env["PATH"], "delegate": found, "supervisor_directory": str(target.supervisor_directory)})
    if found is None or Path(found).resolve() != target.delegate:
        raise VerificationError("candidate_bootstrap_delegate_mismatch", STAGE)
    paths = target.binaries.as_mapping()
    supervisor = target.supervisor_directory
    if target.homebrew_version is not None:
        # The link appears during dispatch. The existing bootstrap core resolves
        # each expected path only after admission and checks the runtime binding.
        supervisor = home / ".local/share/delegation-layer/installations/homebrew/bin"
        if os.path.lexists(supervisor):
            raise VerificationError("candidate_bootstrap_not_fresh", STAGE)
        paths.update({name: supervisor / name for name in INSTALLED_BINARIES if name != "delegate"})
        facts["supervisor_directory"] = str(supervisor)
    installed = InstalledDefaults(
        delegate=Path(found), supervisor_directory=supervisor,
        executables=tuple((name, paths[name]) for name in INSTALLED_BINARIES), env=env,
        state=isolated_default_state_path(home), workspace=workspace, brief=brief, response_directory=responses,
        cpu_guard=cpu_guard)
    facts["state"] = str(installed.state)
    closed = prove_installed_default_bootstrap(
        installed, supervisor_cleanups=ledger, capture_root=capture, disposal=disposal)
    if target.homebrew_version is not None:
        selected = supervisor.resolve(strict=True)
        if (supervisor.readlink() != selected or selected.parent != supervisor.parent / "releases"
                or not selected.name.startswith(target.homebrew_version + "-")):
            raise VerificationError("install_bootstrap_mismatch", STAGE)
        runtime = inspect_binaries(selected, {"binaries": {}})
        if (closed.delegate, closed.runner, closed.client, closed.daemon) != (
                target.delegate, runtime["delegate-run"], runtime["pueue"], runtime["pueued"]):
            raise VerificationError("install_bootstrap_mismatch", STAGE)
        facts["selected_release"] = str(selected)
    return installed.state, closed


def _retained_failure(primary: Exception, *, capture: OwnedDirectory | None,
                      ledger: list[SupervisorCleanup], facts: dict[str, object],
                      disposal: DisposalLeases) -> VerificationError | None:
    """Record the original fault and shut down each pending supervisor once; the root's disposal is the caller's.

    Each shutdown runs under the verification's ``disposal`` owner: a lease the failed shutdown already
    took is reused, never reopened, since a second open of a held flock conflicts with this process's own.

    Returns the refusal to raise, or None when ``primary`` is itself the refusal. An
    interrupted shutdown is recorded with the ledger and keeps propagating.
    """
    facts.update({"status": "failed", "failure": _fault(primary)})
    timeout = _control_timeout(primary)
    if timeout is not None:
        try:
            facts["stall_snapshot"] = _stall_snapshot(timeout, facts.get("state"))
        except BaseException:
            # As in the shutdown loop below: an interruption keeps every pending supervisor recorded.
            _publish_unresolved(ledger, facts)
            raise
    cleanup_faults: list[dict[str, object]] = []
    facts["cleanup_failures"] = cleanup_faults
    for pending in tuple(ledger):
        try:
            if capture is None:
                cleanup_faults.append({"type": "SupervisorUnverified", "message": "no shutdown was verified"})
            else:
                shutdown_pending_private_supervisor(pending, ledger, capture_root=capture, disposal=disposal)
        except Exception as cleanup_error:
            cleanup_faults.append(_fault(cleanup_error))
        except BaseException as interrupted:
            cleanup_faults.append({"type": type(interrupted).__name__, "interrupted": True})
            _publish_unresolved(ledger, facts)
            raise
    if not cleanup_faults:
        del facts["cleanup_failures"]
    if _publish_unresolved(ledger, facts):
        return VerificationError("candidate_bootstrap_unresolved", STAGE)
    del facts["unresolved_ownership"]
    if isinstance(primary, VerificationError):
        return None
    return VerificationError("candidate_bootstrap_failed", STAGE)


def _publish_unresolved(ledger: list[SupervisorCleanup], facts: dict[str, object]) -> list[dict[str, object]]:
    """Record every pending supervisor, then keep each one after an attempted dispatch, with its evidence.

    The local ledger stays authoritative. Its entries are copied into the private facts before any
    fallible observation, so a faulted filter or diagnostic keeps every known entry recorded and
    propagates. Only a completed observation drops an entry whose dispatch never started: without
    a task ID or a config no delegate child ever ran.
    """
    pending = tuple(ledger)
    records: list[dict[str, object]] = [
        {"config": str(entry["config"]), "state": str(entry["state"]), "task_ids": list(entry["task_ids"])}
        for entry in pending]
    facts["unresolved_ownership"] = records
    unresolved: list[dict[str, object]] = []
    for entry, record in zip(pending, records):
        record.update(terminal_cleanup_evidence(entry))
        if entry["task_ids"] or entry["config"].exists() or "owner" in entry:
            _add_shutdown_evidence(record, entry["config"])
            unresolved.append(record)
    facts["unresolved_ownership"] = unresolved
    return unresolved


def _add_shutdown_evidence(record: dict[str, object], config: Path) -> None:
    """Add the private PID and endpoint of one supervisor whose closure no cleanup proved."""
    try:
        pid, endpoint, _ = private_shutdown_evidence(config)
        record.update({"pid": pid, "endpoint": str(endpoint)})
    except (OSError, RuntimeError, ValueError) as error:
        record["evidence"] = _fault(error)
