"""Observe installed executable identities under the fixture transition lease."""

from scripts.acceptance.private_cli.leases.transition import private_fixture_transition
from scripts.acceptance.private_cli.pair_evidence import assert_state_supervisor_pair
from scripts.acceptance.evidence.files import read_json
from scripts.acceptance.directories.policy import require


def observe_installed_package(state, libexec):
    """Read the actual current generation without fabricating historical provenance."""
    with private_fixture_transition(state) as supervisor:
        for name in ("migration.json", "bootstrap.pending", "identity.pending.json"):
            require(not (supervisor / name).exists(), "package observation found pending " + name)
        binding = read_json(supervisor / "supervisor.identity.json")["binding"]
        identity = read_json(supervisor / "daemon.identity.json")
        require(binding.get("executable_identity") == "installed-path-v1"
                and identity.get("executable_identity") == "installed-path-v1",
                "package observation requires installed-path identities")
        require(not binding.get("client_sha256") and not binding.get("daemon_sha256")
                and not identity.get("sha256"), "current installation recorded an executable digest")
        assert_state_supervisor_pair(state, libexec)
        return binding
