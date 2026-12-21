"""Installed executable identity before package removal."""

import unittest
from pathlib import Path
from unittest.mock import patch
from scripts.acceptance.evidence.files import write_json
from scripts.acceptance.private_cli.upgrade import installation as upgrade_installation
from scripts.acceptance.private_cli.upgrade.tests.fixture import InstalledCase


class InstalledUpgradeRecordTests(InstalledCase):
    def record_bytes(self):
        return {name: (self.supervisor / name).read_bytes() for name in
                ("supervisor.identity.json", "daemon.identity.json")}

    def test_observation_preserves_both_records_without_opening_installed_programs(self):
        before = self.record_bytes()
        real_open = Path.open

        def open_record(path, *args, **kwargs):
            if path.parent == self.libexec:
                self.fail("installed program contents were opened")
            return real_open(path, *args, **kwargs)

        with patch.object(Path, "open", open_record):
            result = upgrade_installation.observe_installed_package(self.state, self.libexec)
        self.assertEqual(result, self.binding)
        self.assertEqual(self.record_bytes(), before)

    def test_missing_or_wrong_installed_role_and_pending_transition_preserve_records(self):
        before = self.record_bytes()
        for name in ("pueue", "pueued"):
            executable = self.libexec / name
            executable.chmod(0o600)
            with self.subTest(role=name), self.assertRaisesRegex(RuntimeError, "unexpected installed supervisor"):
                upgrade_installation.observe_installed_package(self.state, self.libexec)
            self.assertEqual(self.record_bytes(), before)
            executable.chmod(0o700)
        (self.supervisor / "migration.json").write_text("{}")
        with self.assertRaisesRegex(RuntimeError, "pending migration"):
            upgrade_installation.observe_installed_package(self.state, self.libexec)
        self.assertEqual(self.record_bytes(), before)

    def test_no_fabricated_historical_or_mixed_executable_identity(self):
        path = self.supervisor / "supervisor.identity.json"
        for binding in ({key: value for key, value in self.binding.items() if key != "executable_identity"},
                        {**self.binding, "daemon_sha256": "historical-value"}):
            write_json(path, {"schema_version": 1, "binding": binding}, replace=True)
            before = self.record_bytes()
            with self.subTest(binding=binding), self.assertRaises(RuntimeError):
                upgrade_installation.observe_installed_package(self.state, self.libexec)
            self.assertEqual(self.record_bytes(), before)


if __name__ == "__main__":
    unittest.main()
