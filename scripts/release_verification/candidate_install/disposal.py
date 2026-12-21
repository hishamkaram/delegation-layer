"""Dispose or retain owned bootstrap roots under the original lease set."""

from __future__ import annotations

from pathlib import Path
import time

from scripts.acceptance.directories.operations import DirectoryOwner
from scripts.acceptance.directories.operations import OwnedDirectory
from scripts.acceptance.directories.operations import release_owned_directories
from scripts.acceptance.private_cli.leases.disposal import DisposalLeases
from scripts.acceptance.private_cli.root_cleanup import remove_private_acceptance_root
from scripts.acceptance.evidence.source import VerificationError
from scripts.release_verification.candidate_install.fault import STAGE, _fault


def _dispose(owner: DirectoryOwner, root_token: OwnedDirectory | None, *, disposal: DisposalLeases,
             managed_roots: tuple[tuple[Path, tuple[str, ...]], ...], verified: bool,
             facts: dict[str, object]) -> None:
    """The local owner's one disposal: only a verified turn removes the root; anything else retains it.

    The disposal owner's lease is released after this removal, never before it. A lease release
    fault is recorded; it fails a verified turn as a cleanup fault and never replaces a propagating one.
    """
    entries = owner.transfer()
    try:
        _remove_or_retain(entries, root_token, disposal=disposal, managed_roots=managed_roots,
                          verified=verified, facts=facts)
    finally:
        lease_released = _release_leases(disposal, facts)
    if not lease_released and verified:
        facts["status"] = "cleanup-failed"
        raise VerificationError("candidate_bootstrap_cleanup_failed", STAGE) from None


def _remove_or_retain(entries: tuple[OwnedDirectory, ...], root_token: OwnedDirectory | None, *,
                      disposal: DisposalLeases, managed_roots: tuple[tuple[Path, tuple[str, ...]], ...],
                      verified: bool, facts: dict[str, object]) -> None:
    """Remove the exact owned root of a verified turn under the held lease; otherwise retain every directory.

    Every token leaves the owner first, so no later step consumes one twice; after a partial
    removal only the still-unconsumed pins are released. A release fault is recorded and never
    replaces the propagating fault; an interrupted disposal is recorded and keeps propagating.
    """
    if not verified:
        facts["root_disposition"] = "retained"
        _release_unconsumed(entries, facts)
        return
    try:
        if root_token is None:
            raise RuntimeError("private acceptance root identity token is required")
        # The shutdown already holds the lease; a root not yet held gets one attempt per lock, no wait.
        remove_private_acceptance_root(root_token, entries, managed_roots, disposal=disposal,
                                       deadline=time.monotonic())
    except (OSError, RuntimeError) as error:
        facts.update({"status": "cleanup-failed", "root_disposition": "retained", "disposal_failure": _fault(error)})
        _release_unconsumed(entries, facts)
        raise VerificationError("candidate_bootstrap_cleanup_failed", STAGE) from None
    except BaseException as interrupted:
        facts.update({"status": "cleanup-interrupted", "root_disposition": "incomplete",
                      "disposal_failure": {"type": type(interrupted).__name__}})
        _release_unconsumed(entries, facts)
        raise
    facts["root_disposition"] = "removed"


def _release_leases(disposal: DisposalLeases, facts: dict[str, object]) -> bool:
    """Release every held root lease; record a fault and return False, keep propagating an interrupt."""
    try:
        disposal.release_all()
    except OSError as error:
        facts["lease_release_failure"] = _fault(error)
        return False
    except BaseException as interrupted:
        facts["lease_release_failure"] = {"type": type(interrupted).__name__}
        raise
    return True


def _release_unconsumed(entries: tuple[OwnedDirectory, ...], facts: dict[str, object]) -> None:
    """Consume the pins no earlier step consumed, retaining every directory."""
    remaining = tuple(entry for entry in entries if not entry.consumed)
    try:
        release_owned_directories(remaining)
    except (OSError, RuntimeError) as error:
        facts["release_failure"] = _fault(error)
    except BaseException as interrupted:
        facts["release_failure"] = {"type": type(interrupted).__name__,
                                    "unconsumed": sum(not entry.consumed for entry in remaining)}
        raise
