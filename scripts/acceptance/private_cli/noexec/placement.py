"""Place the owned state container below the caller-owned noexec parent."""

from scripts.acceptance.private_cli.errors import AcceptanceBlocked
from scripts.acceptance.private_cli.noexec.probe import require_execution_refused


def prepare_state_parent(args, lifetime, run_receipt):
    """Return where the state root lives and the execution temporary root, if the scenario needs one.

    A noexec state parent belongs to the caller. The harness owns, and later
    removes, only the container it creates there and the temporary root it
    creates beneath its own acceptance root.
    """
    if args.noexec_state_parent is None:
        return lifetime.base, None
    try:
        parent = args.noexec_state_parent.resolve(strict=True)
    except OSError as error:
        raise AcceptanceBlocked("noexec-state-parent-unavailable") from error
    temporary_root = lifetime.ownership.create(
        "execution temporary root", lifetime.base / "tmp", lifetime.base
    ).directory
    container = lifetime.ownership.create(
        "noexec private CLI state container", parent / lifetime.base.name, parent
    ).directory
    run_receipt.add_details(noexec_state={"state_container": str(container)})
    probe = require_execution_refused(container, temporary_root)
    run_receipt.add_details(noexec_state={"state_container": str(container), "probe": probe})
    return container, temporary_root
