"""Create and register one fixture before dispatching any scenario."""

import os
from pathlib import Path
import tempfile

from scripts.acceptance.private_cli.fixture.records import FixtureInstallation
from scripts.acceptance.directories.supervisor import socket_parent
from scripts.acceptance.private_cli.errors import AcceptanceBlocked
from scripts.acceptance.private_cli.configuration import EXTERNAL_INSPECTION_HANDOFF_SCENARIO
from scripts.acceptance.private_cli.configuration import EXTERNAL_NOEXEC_STATE_SCENARIO
from scripts.acceptance.private_cli.configuration import PRIVATE_ACCEPTANCE_PREFIX
from scripts.acceptance.private_cli.installation import install_adjacent_candidate
from scripts.acceptance.private_cli.installation import install_package_layout
from scripts.acceptance.private_cli.installation import require_source_root
from scripts.acceptance.private_cli.fixture.pi import install_pi_fixture
from scripts.acceptance.private_cli.fixture.environment import configure_private_environment
from scripts.acceptance.private_cli.fixture.records import fixture_installation_paths
from scripts.acceptance.private_cli.noexec.placement import prepare_state_parent
from scripts.acceptance.private_cli.wrappers.install import install_supervisor_wrappers


def prepare_fixture(args, lease_nonce, legacy_mode, lifetime, response_directory, run_receipt):
    if not os.access("/bin/ps", os.X_OK):
        raise AcceptanceBlocked("shutdown-probe-unavailable")
    source = require_source_root(args.source_root)
    upgraded_source = require_source_root(args.upgraded_source_root or source)
    try:
        pueue_binary = args.pueue.resolve(strict=True)
        pueued_binary = args.pueued.resolve(strict=True)
    except OSError as error:
        raise AcceptanceBlocked("required-binary-unavailable") from error
    run_receipt.phase("fixture_setup")
    acceptance_parent = socket_parent()
    base_path = Path(tempfile.mkdtemp(prefix=PRIVATE_ACCEPTANCE_PREFIX, dir=str(acceptance_parent)))
    lifetime.base_token = lifetime.ownership.adopt_created("private CLI acceptance root", base_path, acceptance_parent)
    lifetime.base = lifetime.base_token.directory
    lifetime.capture_token = lifetime.ownership.create(
        "private control captures", lifetime.base / "private-control-captures", lifetime.base
    )
    state_parent, temporary_root = prepare_state_parent(args, lifetime, run_receipt)
    lifetime.private_config = state_parent / "state" / ".supervisor" / "pueue.yml"
    lifetime.gate = lifetime.base / "blocker-gate"
    old_root = lifetime.old_layout_ownership.create("old package root", lifetime.base / "old", lifetime.base).directory
    baseline_installer = getattr(args, "baseline_pair_installer", None)
    baseline_options = {} if baseline_installer is None else {"pair_installer": baseline_installer}
    lifetime.old_install, old_bin, lifetime.old_libexec = install_package_layout(
        lifetime.old_layout_ownership, source, old_root, not legacy_mode, **baseline_options
    )
    lifetime.delegate = lifetime.old_install / "delegate"
    lifetime.old_layout_owned = lifetime.old_layout_ownership.transfer()
    upgraded_root = lifetime.ownership.create(
        "upgraded package root", lifetime.base / "upgraded", lifetime.base
    ).directory
    provider_bin = lifetime.ownership.create(
        "provider binaries", lifetime.base / "provider-bin", lifetime.base
    ).directory
    home = lifetime.ownership.create("private CLI home", lifetime.base / "home", lifetime.base).directory
    workspace = lifetime.ownership.create("private CLI workspace", lifetime.base / "workspace", lifetime.base).directory
    lifetime.state_token = lifetime.ownership.create("private CLI state", state_parent / "state", state_parent)
    state = lifetime.state_token.directory
    waiter_directory = lifetime.ownership.create(
        "provider waiter directory", lifetime.base / "provider-waiters", lifetime.base
    ).directory
    if args.scenario not in (EXTERNAL_INSPECTION_HANDOFF_SCENARIO, EXTERNAL_NOEXEC_STATE_SCENARIO):
        lifetime.managed_state_roots.append((state, lifetime.attempted_task_ids))
    candidate_version = getattr(args, "candidate_version", "dev")
    candidate_options = {} if candidate_version == "dev" else {"version": candidate_version}
    upgraded_install, upgraded_bin, lifetime.upgraded_libexec = install_package_layout(
        lifetime.ownership, upgraded_source, upgraded_root, True, **candidate_options
    )
    lifetime.delegate = upgraded_install / "delegate"
    response_directory.mkdir(mode=0o700)
    old_daemon_marker = lifetime.base / "old-daemon-starts"
    upgraded_daemon_marker = lifetime.base / "upgraded-daemon-starts"
    install_supervisor_wrappers(args, lifetime, old_daemon_marker, pueue_binary, pueued_binary, upgraded_daemon_marker)
    install_pi_fixture(provider_bin, lifetime.gate, waiter_directory, lease_nonce)

    brief = configure_private_environment(home, lifetime, provider_bin, temporary_root)
    packaged_sources = ()
    if args.scenario == "capacity":
        packaged_sources = tuple(install_adjacent_candidate(
            lifetime.ownership, upgraded_source, lifetime.base / "adjacent-package",
        ).items())
    run_receipt.observe_installations(fixture_installation_paths(
        old_bin, upgraded_bin, lifetime.old_libexec, lifetime.upgraded_libexec,
    ))
    return FixtureInstallation(
        delegate_binary=old_bin / "delegate",
        runner_binary=old_bin / "delegate-run",
        upgraded_delegate_binary=upgraded_bin / "delegate",
        upgraded_runner_binary=upgraded_bin / "delegate-run",
        pueue_binary=pueue_binary,
        pueued_binary=pueued_binary,
        workspace=workspace,
        provider_bin=provider_bin,
        brief=brief,
        upgraded_install=upgraded_install,
        old_daemon_marker=old_daemon_marker,
        upgraded_daemon_marker=upgraded_daemon_marker,
        state=state,
        waiter_directory=waiter_directory,
        lease_nonce=lease_nonce,
        packaged_sources=packaged_sources,
        source_root=upgraded_source,
    )
