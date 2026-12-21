"""Own the scheduler fixture, installed pair and shared service operations."""

import os
from pathlib import Path
import tempfile
import time
import unittest
from unittest.mock import patch

from scripts.acceptance.private_cli.scheduler import cases as cases
from scripts.acceptance.private_cli.scheduler import service as native
from scripts.acceptance.private_cli.fixture.lifetime import FixtureLifetime
from scripts.acceptance.private_cli.fixture.records import FixtureInstallation
from scripts.acceptance.private_cli.receipt import AcceptanceReceipt


ROOT_ID = "a" * 32
SCHEDULE_ID = "b" * 32
FIRST_ID = "c" * 32
SECOND_ID = "d" * 32


class DriverFixture(unittest.TestCase):
    def setUp(self):
        temporary = tempfile.TemporaryDirectory(prefix="scheduler-unit-")
        self.addCleanup(temporary.cleanup)
        self.parent = Path(temporary.name).resolve(strict=True)
        self.lifetime = FixtureLifetime()
        self.base = self.lifetime.ownership.create("unit fixture", self.parent / "fixture", self.parent).directory
        self.lifetime.base = self.base
        self.lifetime.capture_token = self.lifetime.ownership.create("captures", self.base / "captures", self.base)
        self.addCleanup(self.release_tokens)
        self.state = self.base / "state"
        self.state.mkdir()
        self.lifetime.env = {"HOME": str(self.base / "home"), "PATH": str(self.base / "provider-bin") + ":/usr/bin:/bin",
                             "DELEGATE_SCHEDULER_FIXTURE_OWNER_PID": str(os.getpid())}

    def release_tokens(self):
        token = self.lifetime.capture_token
        if token is None:
            raise AssertionError("fixture capture ownership token is absent")
        if not token.consumed:
            self.lifetime.ownership.release()

    def service(self, system="Linux"):
        with patch.object(native.platform, "system", return_value=system):
            return native.SchedulerService(self.lifetime, self.state, self.base / "delegate", time.monotonic() + 30)

    def receipt(self):
        return AcceptanceReceipt(self.parent / "receipt.json", 1, 1, {})

    def case(self, service):
        fixture = FixtureInstallation(
            delegate_binary=self.base / "delegate", runner_binary=self.base / "delegate-run",
            upgraded_delegate_binary=self.base / "delegate", upgraded_runner_binary=self.base / "delegate-run",
            pueue_binary=self.base / "pueue", pueued_binary=self.base / "pueued", workspace=self.base / "workspace",
            provider_bin=self.base / "provider-bin", brief=self.base / "brief", upgraded_install=self.base / "install",
            old_daemon_marker=self.base / "old-starts", upgraded_daemon_marker=self.base / "new-starts",
            state=self.state, waiter_directory=self.base / "waiters", lease_nonce="f" * 32,
        )
        return cases.SchedulerCase(fixture, self.lifetime, self.parent, self.receipt(), service, time.monotonic() + 30,
                                   root_id=ROOT_ID, schedule_id=SCHEDULE_ID)
