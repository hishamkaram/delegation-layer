"""Bounded source installation and constructor cleanup without native actors."""

import json
from pathlib import Path
import tempfile
import sys
from types import SimpleNamespace
import unittest
from unittest.mock import Mock, patch

import scripts.acceptance.contributor.cli as contributor
import scripts.acceptance.supervisor.cli as native
from scripts.acceptance.hermetic.tests.programs import forbid_program_content
from scripts.acceptance.hermetic.tests.programs import source_tree
from scripts.acceptance.hermetic.tests.programs import write_program
from scripts.acceptance.testing.resources import DirectoryPinOwner
from scripts.acceptance.directories.operations import DirectoryOwner
from scripts.acceptance.directories.operations import rollback_owned_directories
from scripts.acceptance.hermetic import case as case_module
from scripts.acceptance.hermetic import installation as installation
from scripts.acceptance.hermetic.cli import main as hermetic_main
from scripts.acceptance.processes.control.contracts import BoundedCommandError
from scripts.acceptance.processes.control.contracts import BoundedCommandResult
from scripts.acceptance.processes.control.contracts import CommandFailure
from scripts.acceptance.evidence import source as source_commands


class EvidenceCommandTests(unittest.TestCase):
    def run_child(self, *, stderr=b"private-command-secret", stdout=b"OUT", maximum=128,
                  capture_stderr=False):
        receipt = {"commands": []}
        program = ("import os, sys; "
                   "sys.stdout.buffer.write(bytes.fromhex(os.environ['FIXTURE_STDOUT'])); "
                   "sys.stderr.buffer.write(bytes.fromhex(os.environ['FIXTURE_STDERR'])); sys.exit(7)")
        environment = {"FIXTURE_STDOUT": stdout.hex(), "FIXTURE_STDERR": stderr.hex()}
        with self.assertRaises(source_commands.VerificationError) as caught:
            if capture_stderr:
                source_commands.command(receipt, "finite-fixture", [sys.executable, "-c", program],
                                        environment, capture=True, capture_stderr=True,
                                        timeout=5, max_output=maximum)
            else:
                source_commands.command(receipt, "finite-fixture", [sys.executable, "-c", program],
                                        environment, capture=True, timeout=5, max_output=maximum)
        return receipt, caught.exception

    def test_normal_exit_retains_opt_in_stderr_without_public_disclosure(self):
        private = b"private-command-secret"
        receipt, error = self.run_child(stderr=private, capture_stderr=True)
        if not isinstance(error, source_commands.CommandExitError):
            self.fail("normal nonzero exit did not retain its typed observation")
        self.assertEqual((error.code, error.stage, error.exit_code, error.stderr),
                         ("command_failed", "finite-fixture", 7, private))
        self.assertEqual(receipt["commands"][0]["exit_code"], 7)
        self.assertEqual(str(error), "command_failed")
        self.assertNotIn(private.decode(), repr(error))
        self.assertNotIn(private.decode(), json.dumps(receipt))

    def test_default_discards_stderr_without_charging_the_stdout_bound(self):
        _, error = self.run_child(stdout=b"x", stderr=b"e" * 1024, maximum=1)
        if not isinstance(error, source_commands.CommandExitError):
            self.fail("normal nonzero exit did not retain its typed observation")
        self.assertEqual((error.exit_code, error.stderr), (7, b""))

    def test_opt_in_streams_keep_the_existing_combined_output_bound(self):
        _, exact = self.run_child(stdout=b"o" * 100, stderr=b"e" * 28, capture_stderr=True)
        if not isinstance(exact, source_commands.CommandExitError):
            self.fail("complete streams at the shared bound were refused")
        self.assertEqual(exact.stderr, b"e" * 28)
        receipt, overflow = self.run_child(stdout=b"o" * 100, stderr=b"e" * 29, capture_stderr=True)
        self.assertIs(type(overflow), source_commands.VerificationError)
        self.assertEqual((overflow.code, overflow.stage), ("command_output_exceeded", "finite-fixture"))
        self.assertIsInstance(receipt["commands"][0]["exit_code"], int)

    def test_lifecycle_faults_preserve_their_canonical_failure(self):
        for reason, exit_code in ((CommandFailure.START_FAILED, None), (CommandFailure.TIMEOUT, 7),
                                  (CommandFailure.TERMINATION_TIMEOUT, None),
                                  (CommandFailure.TERMINATION_FAILED, None),
                                  (CommandFailure.CAPTURE_UNAVAILABLE, 7), (CommandFailure.OUTPUT_EXCEEDED, 7)):
            with self.subTest(reason=reason):
                receipt = {"commands": []}
                failure = BoundedCommandError(reason, exit_code)
                with patch.object(source_commands, "run_bounded_command", side_effect=failure) as run, \
                        self.assertRaises(source_commands.VerificationError) as caught:
                    source_commands.command(receipt, "finite-fixture", ["never-launched"], {},
                                            capture=True, capture_stderr=True)
                self.assertIs(type(caught.exception), source_commands.VerificationError)
                self.assertEqual((caught.exception.code, caught.exception.stage), (reason.value, "finite-fixture"))
                self.assertEqual(receipt["commands"][0]["exit_code"], exit_code)
                run.assert_called_once()

    def test_signal_exit_does_not_gain_normal_exit_authority_from_http_stderr(self):
        receipt = {"commands": []}
        stderr = b"gh: Service Unavailable (HTTP 503) private-command-secret"
        with patch.object(source_commands, "run_bounded_command",
                          return_value=BoundedCommandResult(-15, b"", stderr)) as run, \
                self.assertRaises(source_commands.VerificationError) as caught:
            source_commands.command(receipt, "finite-fixture", ["never-launched"], {},
                                    capture=True, capture_stderr=True)
        self.assertIs(type(caught.exception), source_commands.VerificationError)
        self.assertEqual((caught.exception.code, caught.exception.stage), ("command_failed", "finite-fixture"))
        self.assertEqual(receipt["commands"][0]["exit_code"], -15)
        self.assertNotIn("private-command-secret", repr(caught.exception))
        self.assertNotIn("private-command-secret", json.dumps(receipt))
        run.assert_called_once()


class SourceCommandTests(unittest.TestCase):
    def source(self, root):
        source_tree(root)
        for package in installation.SOURCE_PACKAGES.values():
            (root / package).mkdir(parents=True, exist_ok=True)
        return root

    def test_build_uses_exact_source_role_and_never_inspects_installed_output(self):
        with forbid_program_content(), tempfile.TemporaryDirectory() as temporary:
            source = self.source(Path(temporary).resolve(strict=True))
            target = source / "quoted ' ; install"
            target.mkdir()
            calls = []

            def build(arguments, environment, **options):
                calls.append((arguments, environment, options))
                write_program(Path(arguments[arguments.index("-o") + 1]))
                return BoundedCommandResult(0, b"", b"")

            with patch.object(installation, "run_bounded_command", build):
                for role in installation.SOURCE_PACKAGES:
                    result = installation.build_source_command(source, role, target / role)
                    self.assertEqual(result, target / role)
            for role, (arguments, environment, options) in zip(installation.SOURCE_PACKAGES, calls):
                self.assertEqual(arguments[-1], installation.SOURCE_PACKAGES[role])
                self.assertEqual(arguments[:3] if role == "scheduler_fixture" else arguments[:2],
                                 ["go", "test", "-c"] if role == "scheduler_fixture" else ["go", "build"])
                self.assertEqual(environment["GOTOOLCHAIN"], "local")
                self.assertEqual(options["cwd"], source)
                self.assertEqual(options["timeout"], 900)
                self.assertTrue(options["capture_stderr"])

    def test_invalid_role_occupied_target_and_missing_package_fail_before_launch(self):
        with forbid_program_content(), tempfile.TemporaryDirectory() as temporary:
            source = self.source(Path(temporary).resolve(strict=True))
            target = write_program(source / "installed")
            with patch.object(installation, "run_bounded_command") as command:
                with self.assertRaisesRegex(RuntimeError, "unknown fixture source role"):
                    installation.build_source_command(source, "arbitrary", source / "new")
                with self.assertRaisesRegex(RuntimeError, "occupied"):
                    installation.build_source_command(source, "harness_delegate", target)
                (source / installation.SOURCE_PACKAGES["harness_delegate"]).rmdir()
                with self.assertRaisesRegex(RuntimeError, "unavailable"):
                    installation.build_source_command(source, "harness_delegate", source / "new")
                command.assert_not_called()

    def test_build_failure_preserves_closure_cause_without_private_compiler_output(self):
        with forbid_program_content(), tempfile.TemporaryDirectory() as temporary:
            source = self.source(Path(temporary).resolve(strict=True))
            failure = BoundedCommandError(CommandFailure.TERMINATION_TIMEOUT)
            with patch.object(installation, "run_bounded_command", side_effect=failure):
                with self.assertRaisesRegex(RuntimeError, "command_termination_timeout") as raised:
                    installation.build_source_command(source, "harness_delegate", source / "new")
            self.assertIs(raised.exception.__cause__, failure)
            with patch.object(installation, "run_bounded_command", return_value=BoundedCommandResult(
                    1, b"private compiler output", b"private settings")):
                with self.assertRaisesRegex(RuntimeError, "exit 1") as raised:
                    installation.build_source_command(source, "harness_delegate", source / "new")
            self.assertNotIn("private", str(raised.exception))

    def test_driver_bindings_keep_config_integrity_without_program_reads(self):
        with forbid_program_content(), tempfile.TemporaryDirectory() as temporary:
            root = Path(temporary).resolve(strict=True)
            source = self.source(root)
            pueue, pueued = write_program(root / "pueue"), write_program(root / "pueued")
            for module, cls, count in ((contributor, contributor.ContributorAcceptance, 3),
                                       (native, native.NativeSuite, 4)):
                with self.subTest(driver=cls.__name__):
                    process_owner = Mock()
                    version_dir = root / cls.__name__
                    version_dir.mkdir()
                    (version_dir / "stdout").write_text("pueue 4.0.4\n")
                    version = SimpleNamespace(directory=version_dir)
                    other_dir = version_dir / "daemon"
                    other_dir.mkdir()
                    (other_dir / "stdout").write_text("pueued 4.0.4\n")
                    discovery = SimpleNamespace(json=lambda: {"providers": [{"id": contributor.PROVIDER}]})
                    process_owner.run.side_effect = ([version, SimpleNamespace(directory=other_dir), discovery]
                                                     if module is contributor else RuntimeError("stop before actor"))
                    process_owner.start.side_effect = RuntimeError("stop before actor")
                    calls = []

                    def build(_source, role, target):
                        calls.append(role)
                        return write_program(target)

                    with patch.object(module, "Processes", return_value=process_owner), \
                            patch.object(module, "build_source_command", build):
                        owner = cls(source, pueue, pueued, root / (cls.__name__ + "-evidence"))
                    try:
                        self.assertEqual(len(calls), count)
                        with patch("platform.platform", return_value="actorless-host"), \
                                patch("platform.machine", return_value="actorless-machine"), \
                                self.assertRaisesRegex(RuntimeError, "stop before actor"):
                            owner.setup()
                        binding = json.loads((owner.output / "binding.json").read_text())
                        self.assertNotIn("binaries", binding)
                        self.assertEqual(binding["executables"]["pueue"], str(pueue))
                        self.assertTrue(binding["config_sha256"])
                        if isinstance(owner, native.NativeSuite):
                            profile = json.loads(owner.profile.read_text())
                            self.assertNotIn("provider_sha256", profile)
                            self.assertTrue(profile["provider_config_sha256"])
                            self.assertIn("provider ' ; literal", str(owner.provider))
                    finally:
                        self.assertTrue(rollback_owned_directories(owner.owned_directories))

    def test_all_constructors_retain_only_when_build_wait_is_unproven(self):
        with forbid_program_content(), tempfile.TemporaryDirectory() as temporary:
            root = self.source(Path(temporary).resolve(strict=True))
            pueue, pueued = write_program(root / "pueue"), write_program(root / "pueued")
            for module, cls in ((case_module, case_module.Case),
                                (contributor, contributor.ContributorAcceptance), (native, native.NativeSuite)):
                for code in (None, 1):
                    with self.subTest(driver=cls.__name__, exit_code=code):
                        directory_owner = DirectoryPinOwner(self)
                        if cls is case_module.Case:
                            owner = object.__new__(case_module.Case)
                        elif cls is contributor.ContributorAcceptance:
                            owner = object.__new__(contributor.ContributorAcceptance)
                        else:
                            owner = object.__new__(native.NativeSuite)
                        error = BoundedCommandError(CommandFailure.TERMINATION_TIMEOUT, code)
                        with patch.object(module, "DirectoryOwner", return_value=directory_owner), \
                                patch.object(module, "build_source_command", side_effect=error), \
                                patch.object(module, "Processes", return_value=Mock()):
                            with self.assertRaises((RuntimeError, BoundedCommandError)) as raised:
                                if isinstance(owner, case_module.Case):
                                    case_module.Case.__init__(owner, suite=SimpleNamespace(source_root=root), case_id="CLOSURE")
                                elif isinstance(owner, contributor.ContributorAcceptance):
                                    contributor.ContributorAcceptance.__init__(
                                        owner, root, pueue, pueued, root / (cls.__name__ + str(code)))
                                else:
                                    native.NativeSuite.__init__(
                                        owner, root, pueue, pueued, root / (cls.__name__ + str(code)))
                        self.assertEqual(owner.base.exists(), code is None)
                        if code is None:
                            self.assertIn(str(owner.base), str(raised.exception))
                            # This test has no actual child. Reacquire the retained
                            # fixture only after checking the production refusal.
                            cleanup = DirectoryOwner()
                            cleanup.adopt_created("retained fixture", owner.base, owner.base.parent)
                            self.assertTrue(cleanup.rollback())
                            self.assertFalse(owner.base.exists())
                        self.assertEqual(owner.base.parent, Path.home().resolve(strict=True))

    def test_retired_tools_flag_is_refused_before_any_driver_is_created(self):
        for main in (contributor.main, native.main, hermetic_main):
            arguments = ["acceptance", "--tools", "/installed", "--output", "/evidence"]
            if main is not hermetic_main:
                arguments += ["--pueue", "/pueue", "--pueued", "/pueued"]
            with self.subTest(main=main.__module__), forbid_program_content(), \
                    patch("sys.argv", arguments), patch("sys.stderr"):
                with self.assertRaises(SystemExit) as raised:
                    main()
                self.assertEqual(raised.exception.code, 2)
