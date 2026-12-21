"""Keep every governed source in the default gate."""

from pathlib import Path
import io
import tempfile
import unittest
from unittest.mock import patch

from scripts.maintainability.ownership import catalog, cli as verifier, scan


class AcceptanceOwnershipDiscoveryTests(unittest.TestCase):
    def setUp(self):
        directory = tempfile.TemporaryDirectory(prefix="acceptance-discovery-")
        self.addCleanup(directory.cleanup)
        workspace = Path(directory.name) / "source"
        workspace.mkdir()
        alias = Path(directory.name) / "alias"
        alias.symlink_to(workspace, target_is_directory=True)
        self.scripts = alias.resolve() / "scripts"
        self.scripts.mkdir()
        self.enterContext(patch.object(catalog, "SCRIPT_DIRECTORY", self.scripts))
        self.governed = self.write_source("release_tests/homebrew/test_render.py")
        self.initializer = self.write_source("acceptance/__init__.py")

    def write_source(self, relative: str, source: str = "") -> Path:
        path = self.scripts / relative
        path.parent.mkdir(parents=True, exist_ok=True)
        path.write_text(source, encoding="utf-8")
        return path

    def test_discovery_includes_all_nested_package_python_files_in_order(self):
        expected = {
            self.write_source("acceptance/__init__.py"),
            self.write_source("acceptance/owners.py"),
            self.write_source("acceptance/nested/__init__.py"),
            self.write_source("acceptance/nested/neutral.py"),
            self.write_source("acceptance/nested/test_helpers.py"),
            self.governed,
        }
        self.write_source("unrelated.py")
        self.write_source("acceptance/nested/tests/test_helpers.py")
        self.write_source("acceptance/testing/shared.py")
        self.write_source("acceptance_backup/owners.py")
        self.write_source("acceptance/nested/README.md")
        self.assertEqual(catalog.production_paths(), tuple(sorted(expected)))

    def test_missing_package_is_not_silently_ignored(self):
        self.initializer.unlink()
        missing = self.scripts / "acceptance" / "__init__.py"
        self.assertEqual(catalog.production_paths(), tuple(sorted({missing, self.governed})))
        self.assertIn(missing, {item.path for item in scan.find_violations(catalog.production_paths())})

    def test_default_gate_rejects_nested_renamed_modules_and_aliases(self):
        cases = (
            ("import shutil as fs\nremove = fs.rmtree\nremove(root)\n",
             "recursive-removal"),
            ("import subprocess as sp\nspawn = sp.Popen\nspawn(argv)\n",
             "direct-process-owner"),
            ("import subprocess as sp\nexecute = sp.run\nexecute(argv)\n",
             "direct-process-owner"),
            ("from scripts.acceptance.processes.operations import Processes as P\n"
             "Factory = P\nFactory(path)\n", "process-capture-owner"),
            ("from scripts.acceptance.directories.operations import DirectoryOwner as D\n"
             "Alias = D\nAlias.register(path)\n", "legacy-register"),
            ("from scripts.acceptance.directories.operations import remove_owned_directory as remove\n"
             "remove(directory=path, parent=parent)\n", "path-only-removal"),
            ("import functools as f\n"
             "from scripts.acceptance.processes.operations import Processes as P\n"
             "bind = f.partial\nbind(P)\n", "process-capture-owner"),
            ("class ProcessBook:\n    pass\n", "duplicate-process-owner"),
        )
        for index, (source, kind) in enumerate(cases):
            with self.subTest(kind=kind):
                path = self.write_source(
                    f"acceptance/nested/case_{index}/neutral.py", source)
                self.addCleanup(path.unlink)
                violations = scan.find_violations(catalog.production_paths())
                self.assertIn((path, kind), [(item.path, item.kind) for item in violations])
                with patch.object(verifier.sys, "stderr", io.StringIO()) as errors:
                    self.assertEqual(verifier.main(), 1)
                self.assertIn(f"{path}:", errors.getvalue())

    def test_default_gate_accepts_nested_canonical_owner_calls_and_aliases(self):
        path = self.write_source(
            "acceptance/nested/neutral.py",
            "from scripts.acceptance.directories import operations as directory\n"
            "from scripts.acceptance.processes import operations as process\n"
            "from functools import partial as bind\n"
            "Owner = directory.DirectoryOwner\n"
            "owner = Owner()\n"
            "token = owner.create('capture', path, parent)\n"
            "Factory = process.Processes\n"
            "Factory(path, capture_root=token)\n"
            "OwnedFactory = bind(Factory, owner=owner)\n"
            "OwnedFactory(path)\n"
            "remove = directory.remove_owned_directory\n"
            "remove(token)\n")
        self.assertEqual(catalog.production_paths(), tuple(sorted({path, self.governed, self.initializer})))
        with patch.object(verifier.sys, "stderr", io.StringIO()) as errors:
            self.assertEqual(verifier.main(), 0)
        self.assertEqual(errors.getvalue(), "")

    def test_default_gate_rejects_raw_children_in_the_governed_test(self):
        for source in ("import subprocess\nsubprocess.run(argv, check=False)\n",
                       "from subprocess import run as execute\nexecute(argv)\n"):
            with self.subTest(source=source):
                self.governed.write_text(source, encoding="utf-8")
                violations = scan.find_violations(catalog.production_paths())
                self.assertEqual([(item.path, item.kind) for item in violations],
                                 [(self.governed, "direct-process-owner")])
                with patch.object(verifier.sys, "stderr", io.StringIO()) as errors:
                    self.assertEqual(verifier.main(), 1)
                self.assertIn(f"{self.governed}:", errors.getvalue())

    def test_signal_guard_includes_fixture_paths_outside_the_process_gate(self):
        child = self.write_source("acceptance/nested/tests/child.py", "import os\nos.kill(pid, number)\n")
        with patch.object(verifier.sys, "stderr", io.StringIO()) as errors:
            self.assertEqual(verifier.main(), 1)
        self.assertIn(f"{child}:2:", errors.getvalue())
        self.assertIn("direct-signal", errors.getvalue())
        child.write_text("import os\nos.kill(pid, 0)\n")
        self.assertEqual(verifier.main(), 0)

    def test_missing_governed_test_fails_the_default_gate(self):
        self.governed.unlink()
        violations = scan.find_violations(catalog.production_paths())
        self.assertEqual([(item.path, item.kind) for item in violations], [(self.governed, "source")])

    def test_nested_copies_of_owner_and_fixture_filenames_are_not_exempt(self):
        common = self.write_source(
            "acceptance/nested/operations.py",
            "import shutil\nshutil.rmtree(root)\nclass Process:\n    pass\n")
        fixture = self.write_source(
            "acceptance/nested/acceptance/private_cli/cli.py",
            "from subprocess import Popen as spawn\nspawn(argv)\n")
        violations = scan.find_violations(catalog.production_paths())
        self.assertEqual(
            {(item.path, item.kind) for item in violations},
            {(common, "recursive-removal"), (common, "duplicate-process-owner"),
             (fixture, "direct-process-owner")})


if __name__ == "__main__":
    unittest.main()
