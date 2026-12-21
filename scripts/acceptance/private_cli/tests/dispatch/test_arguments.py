"""Private dispatch argument rejection before fixture setup."""

from contextlib import redirect_stderr
import io
import json
from pathlib import Path
import sys
import tempfile
from unittest.mock import patch
import os

repository_root = str(Path(__file__).resolve().parents[5])
if repository_root not in sys.path:
    sys.path.insert(0, repository_root)

from scripts.acceptance.private_cli import configuration as private_cli_configuration
from scripts.acceptance.private_cli import errors as private_cli_errors
from scripts.acceptance.private_cli import application as application_impl
from scripts.acceptance.private_cli.tests.dispatch.fixture import DispatchCase


class PrivateDispatchArgumentsTests(DispatchCase):
    def test_non_capacity_task_count_is_rejected_before_fixture_setup(self):
        for total in (0, 1, 199, 201):
            with self.subTest(total=total):
                errors = io.StringIO()
                with patch.object(sys, "argv", self.arguments(total, 8)), \
                        patch.object(tempfile, "mkdtemp") as setup, \
                        redirect_stderr(errors):
                    with self.assertRaises(SystemExit) as raised:
                        application_impl.main()
                self.assertEqual(raised.exception.code, 2)
                self.assertIn("must be exactly 200", errors.getvalue())
                setup.assert_not_called()

    def test_default_stop_requires_exact_three_tasks_before_fixture_setup(self):
        for total in (0, 1, 2, 200):
            with self.subTest(total=total):
                errors = io.StringIO()
                with patch.object(
                        sys, "argv",
                        self.arguments(total, 2, scenario=private_cli_configuration.DEFAULT_STOP_SCENARIO)), \
                        patch.object(tempfile, "mkdtemp") as setup, \
                        redirect_stderr(errors):
                    with self.assertRaises(SystemExit) as raised:
                        application_impl.main()
                self.assertEqual(raised.exception.code, 2)
                self.assertIn("must be exactly 3", errors.getvalue())
                setup.assert_not_called()

    def test_external_handoff_requires_exact_two_tasks_before_fixture_setup(self):
        for total in (0, 1, 3, 200):
            with self.subTest(total=total):
                errors = io.StringIO()
                with patch.object(
                        sys, "argv",
                        self.arguments(
                            total, 2,
                            scenario=private_cli_configuration.EXTERNAL_INSPECTION_HANDOFF_SCENARIO,
                        )), \
                        patch.object(tempfile, "mkdtemp") as setup, \
                        redirect_stderr(errors):
                    with self.assertRaises(SystemExit) as raised:
                        application_impl.main()
                self.assertEqual(raised.exception.code, 2)
                self.assertIn("must be exactly 2", errors.getvalue())
                setup.assert_not_called()

    def test_external_handoff_rejects_runtime_only_before_fixture_setup(self):
        arguments = self.arguments(
            2, 2, scenario=private_cli_configuration.EXTERNAL_INSPECTION_HANDOFF_SCENARIO,
        ) + ["--runtime-only"]
        errors = io.StringIO()
        with patch.object(sys, "argv", arguments), \
                patch.object(tempfile, "mkdtemp") as setup, \
                redirect_stderr(errors):
            with self.assertRaises(SystemExit) as raised:
                application_impl.main()
        self.assertEqual(raised.exception.code, 2)
        self.assertIn("cannot be runtime-only", errors.getvalue())
        setup.assert_not_called()

    def test_invalid_workers_are_rejected_before_fixture_setup(self):
        for workers in (0, -1, "1.5", "not-an-integer"):
            with self.subTest(workers=workers):
                errors = io.StringIO()
                with patch.object(sys, "argv", self.arguments(200, workers)), \
                        patch.object(tempfile, "mkdtemp") as setup, \
                        redirect_stderr(errors):
                    with self.assertRaises(SystemExit) as raised:
                        application_impl.main()
                self.assertEqual(raised.exception.code, 2)
                self.assertIn("--dispatch-workers", errors.getvalue())
                setup.assert_not_called()

    def test_missing_shutdown_probe_is_rejected_before_fixture_setup(self):
        output = self.root / "receipt.json"
        with patch.object(sys, "argv", self.arguments(200, 8, output)), \
                patch.object(os, "access", return_value=False), \
                patch.object(tempfile, "mkdtemp") as setup:
            with self.assertRaises(private_cli_errors.AcceptanceBlocked):
                application_impl.main()
        setup.assert_not_called()
        receipt = json.loads(output.read_text())
        self.assertEqual(receipt["result"], "BLOCKED")
        self.assertEqual(receipt["failure"]["code"], "shutdown-probe-unavailable")
        self.assertEqual(receipt["counts"]["admitted_task_count"], 0)

    def test_existing_output_is_rejected_before_fixture_setup(self):
        for destination in ("receipt.json", "receipt.json.responses"):
            with self.subTest(destination=destination):
                output = self.root / "receipt.json"
                output.unlink(missing_ok=True)
                response_directory = self.root / "receipt.json.responses"
                if response_directory.exists():
                    response_directory.rmdir()
                occupied = self.root / destination
                if occupied.suffix == ".responses":
                    occupied.mkdir()
                else:
                    occupied.write_text("old receipt\n")
                with patch.object(sys, "argv", self.arguments(200, 8, output)), \
                        patch.object(tempfile, "mkdtemp") as setup:
                    with self.assertRaisesRegex(RuntimeError, "already exists"):
                        application_impl.main()
                setup.assert_not_called()
                if occupied.is_dir():
                    occupied.rmdir()
                else:
                    occupied.unlink()
