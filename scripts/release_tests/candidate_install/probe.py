"""No-spawn bootstrap probe fixture and owned resource lifecycle."""

from __future__ import annotations

import errno
from pathlib import Path
import os
import unittest
from typing import TypeVar
from unittest import mock

from scripts.release_tests.release_fixture import FixtureTree
from scripts.acceptance.testing.resources import open_descriptors
from scripts.acceptance.private_cli import capture as capture
from scripts.acceptance.private_cli.leases import disposal as leases
from scripts.acceptance.private_cli import root_cleanup as root_cleanup
from scripts.acceptance.private_cli.packaged_defaults import INSTALLED_BINARIES
from scripts.acceptance.private_cli.packaged_defaults import isolated_default_state_path
from scripts.release_verification.candidate_install import bootstrap as bootstrap
from scripts.release_verification.candidate_install.probe import BootstrapTarget
from scripts.acceptance.evidence.source import VerificationError
from scripts.release_verification.installation import installed_executables


ROOT_ID = "1" * 32


TASK_ID = "2" * 32


ExpectedError = TypeVar("ExpectedError", bound=BaseException)


class ProbeCase(unittest.TestCase):
    def setUp(self) -> None:
        self.tree = FixtureTree.open(prefix="candidate-bootstrap-test", label="candidate bootstrap test fixture")
        self.addCleanup(self.tree.dispose)
        # No child ever starts: the guard replaces the capture owner's launch before any setup.
        self.spawns: list[dict[str, str]] = []
        self.commands: list[list[str]] = []
        self.on_spawn = None
        self.guard = mock.patch.object(capture.subprocess, "Popen", self.no_spawn)
        self.guard.start()
        self.addCleanup(self.guard.stop)
        self.parent = self.tree.root / "home"
        self.installed = self.tree.root / "install" / "bin"
        self.parent.mkdir()
        self.installed.mkdir(parents=True)
        for name in INSTALLED_BINARIES:
            path = self.installed / name
            path.write_bytes(b"#!/bin/sh\nexit 0\n")
            path.chmod(0o755)
        self.target = BootstrapTarget(
            command_directory=self.installed, delegate=(self.installed / "delegate").resolve(),
            supervisor_directory=self.installed, binaries=installed_executables({name: (self.installed / name).resolve() for name in INSTALLED_BINARIES}))
        self.receipt: dict = {"candidate_install": {}}
        self.locations: dict[str, Path] = {}
        self.probe = bootstrap.InstalledBootstrapProbe(receipt=self.receipt, locations=self.locations,
                                                       parent=self.parent)
        self.installs: list = []
        self.disposals: list = []
        # A closed turn's closure record is Go-written; its read is the one edge replaced for the removal.
        closure = mock.patch.object(root_cleanup, "authorize_managed_lifetime_closure", return_value=CLOSURE)
        closure.start()
        self.addCleanup(closure.stop)

    def make_state(self, installed) -> None:
        """The private state root a closed turn leaves: its supervisor directory with the three lock files."""
        for name in ("transition.lock", "bootstrap.lock", ELECTION):
            path = installed.state / ".supervisor" / name
            path.parent.mkdir(mode=0o700, parents=True, exist_ok=True)
            path.touch(mode=0o600)

    def facts(self) -> dict:
        return self.receipt["candidate_install"]["bootstrap"]

    def no_spawn(self, command, *, env, **_streams):
        """Record the refused launch, run the case's hook, then fail it as the OS would."""
        self.spawns.append(dict(env))
        self.commands.append(list(command))
        if self.on_spawn is not None:
            self.on_spawn(env)
        raise OSError(errno.EPERM, "no child may start in this test")

    def call(self, expected: type[ExpectedError]) -> ExpectedError:
        """Call the public probe once; every pin it held must be released whatever escapes."""
        before = open_descriptors()
        with self.assertRaises(expected) as caught:
            self.probe(self.target)
        self.assertEqual(open_descriptors(), before, "the probe left owned directory pins open")
        self.assertIsInstance(caught.exception, expected)
        return caught.exception

    def config_on_spawn(self, env) -> Path:
        """The launch control a dispatch that wrote its private config before failing would leave."""
        config = isolated_default_state_path(Path(env["HOME"])) / ".supervisor" / "pueue.yml"
        config.parent.mkdir(parents=True)
        config.write_text("fixture\n")
        return config

    def dispatched_record(self) -> dict[str, object]:
        """The minimal ledger record of the one real-core dispatch the guard refused."""
        (command,) = self.commands
        state = isolated_default_state_path(Path(self.spawns[0]["HOME"]))
        return {"config": str(state / ".supervisor" / "pueue.yml"), "state": str(state),
                "task_ids": [command[command.index("--id") + 1]]}

    def replace_root(self) -> int:
        """Move the created root aside and put a new directory at its path; return the original inode."""
        root = self.locations["bootstrap_root"]
        moved = self.tree.root / "moved-root"
        os.rename(root, moved)
        root.mkdir()
        return moved.stat().st_ino

    def core(self, outcome):
        """Replace the shared core: record its inputs, then return or raise ``outcome(installed, ledger)``."""
        def run(installed, *, supervisor_cleanups, capture_root, disposal=None):
            self.installs.append((installed, capture_root))
            self.disposals.append(disposal)
            return outcome(installed, supervisor_cleanups)
        return mock.patch.object(bootstrap, "prove_installed_default_bootstrap", run)

    def pending(self, installed, ledger, *, config: bool) -> dict:
        entry = {"delegate": installed.delegate, "client": installed.supervisor_directory / "pueue", "config": installed.config,
                 "env": installed.env, "state": installed.state, "task_ids": [TASK_ID]}
        if config:
            installed.config.parent.mkdir(parents=True)
            installed.config.write_text("fixture\n")
        ledger.append(entry)
        return entry

    def entry(self, installed, ledger, name: str, *, task_ids: list[str], config: bool) -> dict[str, object]:
        """Register one more supervisor below the probe HOME; return its expected minimal record."""
        state = Path(installed.env["HOME"]) / name
        entry = {"delegate": installed.delegate, "client": installed.supervisor_directory / "pueue", "config": state / ".supervisor" / "pueue.yml",
                 "env": installed.env, "state": state, "task_ids": task_ids}
        if config:
            entry["config"].parent.mkdir(parents=True)
            entry["config"].write_text("fixture\n")
        ledger.append(entry)
        return {"config": str(entry["config"]), "state": str(state), "task_ids": list(task_ids)}

    def published(self) -> list[dict[str, object]]:
        """The minimal fields of every recorded supervisor, without its optional evidence."""
        return [{name: record[name] for name in ("config", "state", "task_ids")}
                for record in self.facts().get("unresolved_ownership", [])]

    def assertRetained(self, code: str) -> Path:
        with self.assertRaises(VerificationError) as caught:
            self.probe(self.target)
        self.assertEqual(caught.exception.code, code)
        root = self.locations["bootstrap_root"]
        self.assertTrue(root.is_dir())
        self.assertEqual(self.facts()["root"], str(root))
        return root


ELECTION = leases.DISPOSAL_ELECTION_LOCK


CLOSURE = {"root_id": ROOT_ID, "inspections": {}, "tasks": {
    TASK_ID: {"worker_wait": {"result": "success"}, "termination": {"cause": "completed", "scope_empty": True}}}}
