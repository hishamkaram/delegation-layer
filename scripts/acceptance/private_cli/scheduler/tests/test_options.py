"""Validate scheduler acceptance setup and option parsing."""

from dataclasses import replace
from pathlib import Path
import sys
import unittest

repository_root = str(Path(__file__).resolve().parents[5])
if repository_root not in sys.path:
    sys.path.insert(0, repository_root)

from scripts.acceptance.private_cli.scheduler import acceptance as application
from scripts.acceptance.private_cli.scheduler.tests.driver import DriverFixture


class SchedulerOptionTests(DriverFixture):
    def test_output_refuses_existing_directory_and_preserves_contents(self):
        marker = self.parent / "kept"
        marker.write_text("existing data")
        with self.assertRaises(FileExistsError):
            application.output_directory(self.parent, self.lifetime.old_layout_ownership)
        self.assertEqual(marker.read_text(), "existing data")

    def test_default_source_and_supervisor_paths_are_repository_selections(self):
        selected = application.parse_arguments([])
        self.assertEqual(selected.source_root, application.REPOSITORY)
        self.assertEqual(selected.pueue, application.REPOSITORY / "bin" / "test-supervisor" / "pueue")
        self.assertEqual(selected.pueued, application.REPOSITORY / "bin" / "test-supervisor" / "pueued")
        self.assertIsNone(selected.output)
        self.assertEqual(selected.hosting, "managed-host")
        self.assertEqual(replace(selected, scenario="successive").scenario, "successive")

    def test_explicit_service_mode_preserves_optional_legacy_hosting(self):
        self.assertEqual(application.parse_arguments(["--hosting", "service"]).hosting, "service")
        with self.assertRaises(SystemExit):
            application.parse_arguments(["--hosting", "other"])


if __name__ == "__main__":
    unittest.main()
