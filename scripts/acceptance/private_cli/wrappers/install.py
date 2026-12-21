"""Select intact supervisor pairs or instrumented fixtures for the selected scenario."""

from scripts.acceptance.private_cli.configuration import SUPERVISOR_UPGRADE_RECOVERY_SCENARIO
from scripts.acceptance.private_cli.installation import install_supervisor_pair
from scripts.acceptance.private_cli.wrappers.calls import install_wrapper


def install_supervisor_wrappers(args, lifetime, old_daemon_marker, pueue_binary, pueued_binary, upgraded_daemon_marker):
    if args.scenario == SUPERVISOR_UPGRADE_RECOVERY_SCENARIO:
        for destination in (lifetime.old_libexec, lifetime.upgraded_libexec):
            install_supervisor_pair(destination)
    else:
        install_wrapper(
            lifetime.old_libexec / "pueue", pueue_binary, lifetime.base / "old-client-starts", "old-install", "client"
        )
        install_wrapper(lifetime.old_libexec / "pueued", pueued_binary, old_daemon_marker, "old-install", "daemon")
        install_wrapper(
            lifetime.upgraded_libexec / "pueue",
            pueue_binary,
            lifetime.base / "upgraded-client-starts",
            "upgraded-install",
            "client",
        )
        install_wrapper(
            lifetime.upgraded_libexec / "pueued", pueued_binary, upgraded_daemon_marker, "upgraded-install", "daemon"
        )
