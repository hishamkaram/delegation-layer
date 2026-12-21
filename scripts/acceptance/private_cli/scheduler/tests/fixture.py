"""One scheduler fixture and its full ownership cleanup for default and upgrade cases."""

from pathlib import Path
import tempfile
import time
import unittest
from unittest.mock import patch

from scripts.acceptance.private_cli.scheduler import cases as cases
from scripts.acceptance.private_cli.scheduler import default as default
from scripts.acceptance.private_cli.scheduler import host as foreground
from scripts.acceptance.private_cli import packaged_defaults as packaged_defaults
from scripts.acceptance.private_cli.configuration import PRIVATE_ACCEPTANCE_PREFIX
from scripts.acceptance.private_cli.fixture.lifetime import FixtureLifetime
from scripts.acceptance.private_cli.fixture.records import FixtureInstallation
from scripts.acceptance.private_cli.receipt import AcceptanceReceipt


class SchedulerFixture(unittest.TestCase):
    def setUp(self):
        temporary = tempfile.TemporaryDirectory(prefix="scheduler-default-unit-")
        self.addCleanup(temporary.cleanup)
        self.parent = Path(temporary.name).resolve(strict=True)
        self.lifetime = FixtureLifetime()
        self.lifetime.base_token = self.lifetime.ownership.create(
            "unit fixture profile", self.parent / (PRIVATE_ACCEPTANCE_PREFIX + "default"), self.parent,
        )
        self.base = self.lifetime.base_token.directory
        self.lifetime.base = self.base
        self.lifetime.capture_token = self.lifetime.ownership.create("captures", self.base / "captures", self.base)
        self.addCleanup(self.release_tokens)
        home = self.lifetime.ownership.create("home", self.base / "home", self.base).directory
        workspace = self.lifetime.ownership.create("workspace", self.base / "workspace", self.base).directory
        state = self.lifetime.ownership.create("original state", self.base / "state", self.base).directory
        self.lifetime.env = {"HOME": str(home), "XDG_CONFIG_HOME": str(self.parent / "unowned-config"),
                             "PATH": "/usr/bin:/bin"}
        self.lifetime.old_install = self.base
        self.lifetime.old_libexec = self.base / "libexec"
        self.lifetime.managed_state_roots.append((state, self.lifetime.attempted_task_ids))
        self.lifetime.private_config = state / ".supervisor" / "pueue.yml"
        self.fixture = FixtureInstallation(
            delegate_binary=self.base / "delegate", runner_binary=self.base / "delegate-run",
            upgraded_delegate_binary=self.base / "delegate", upgraded_runner_binary=self.base / "delegate-run",
            pueue_binary=self.base / "pueue", pueued_binary=self.base / "pueued", workspace=workspace,
            provider_bin=self.base / "provider-bin", brief=self.base / "brief", upgraded_install=self.base / "install",
            old_daemon_marker=self.base / "old-starts", upgraded_daemon_marker=self.base / "new-starts",
            state=state, waiter_directory=self.base / "waiters", lease_nonce="f" * 32,
        )
        self.receipt = AcceptanceReceipt(self.parent / "receipt.json", 1, 1, {})

    def release_tokens(self):
        token = self.lifetime.base_token
        if token is None:
            raise AssertionError("fixture base ownership token is absent")
        if not token.consumed:
            self.lifetime.ownership.release()

    def bound_fixture(self, system="Linux"):
        with patch.object(packaged_defaults.platform, "system", return_value=system):
            return default.bind_default_fixture(self.fixture, self.lifetime)

    def case(self, *, use_default=True):
        fixture = self.bound_fixture() if use_default else self.fixture
        host = foreground.SchedulerHost(self.lifetime, fixture.state, self.base / "delegate",
                                        time.monotonic() + 30, default_root=use_default)
        return cases.SchedulerCase(fixture, self.lifetime, self.parent, self.receipt, host,
                                   time.monotonic() + 30, default_root=use_default)
