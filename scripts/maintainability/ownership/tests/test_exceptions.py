"""Keep resource permissions pinned to their exact canonical paths."""

from pathlib import Path
import unittest
from unittest.mock import patch

from scripts.maintainability.ownership import catalog, cli as verifier, scan


class AcceptanceOwnershipExceptionTests(unittest.TestCase):
    def test_owner_and_fixture_exceptions_remain_exact_canonical_paths(self):
        scripts = Path(verifier.__file__).resolve().parents[2]
        self.assertEqual(catalog.DIRECTORY_OWNER, scripts / "acceptance" / "directories" / "operations.py")
        self.assertEqual(
            catalog.DIRECT_FIXTURE_SUBPROCESS_FILES,
            frozenset({scripts / "acceptance" / "private_cli" / "capture.py"}))

    def test_only_exact_fixture_path_can_call_direct_popen(self):
        scripts = Path(verifier.__file__).resolve().parents[2]
        paths = (
            scripts / "acceptance" / "private_cli" / "capture.py",
            scripts / "acceptance/private_cli/cli.py",
            scripts / "acceptance/private_cli/cli_copy.py",
            scripts / "acceptance" / "nested" / "private_cli.py",
        )
        source = "import subprocess as sp\nspawn = sp.Popen\nspawn(argv)\n"
        with patch.object(Path, "read_text", return_value=source):
            violations = scan.find_violations(paths)
        self.assertEqual(
            {(item.path, item.kind) for item in violations},
            {(path, "direct-process-owner") for path in paths[1:]})

    def test_canonical_owners_may_call_every_subprocess_api(self):
        scripts = Path(verifier.__file__).resolve().parents[2]
        source = "import subprocess\n" + "".join(
            f"subprocess.{api}(argv)\n" for api in sorted(catalog.SUBPROCESS_APIS))
        for path in (catalog.PROCESS_OWNER,
                     scripts / "acceptance" / "private_cli" / "capture.py"):
            with self.subTest(path=path), patch.object(Path, "read_text", return_value=source):
                self.assertEqual(scan.find_violations((path,)), ())

    def test_real_homebrew_test_is_governed_and_uses_the_shared_owner(self):
        path = Path(verifier.__file__).resolve().parents[2] / "release_tests/homebrew/test_render.py"
        self.assertIn(path, catalog.production_paths())
        self.assertEqual(scan.find_violations((path,)), ())

    def test_fixture_exception_does_not_allow_directory_or_process_ownership(self):
        scripts = Path(verifier.__file__).resolve().parents[2]
        source = (
            "import subprocess\nsubprocess.Popen(argv)\n"
            "import shutil\nshutil.rmtree(root)\n"
            "subprocess.run(['rm', '-rf', root])\n"
            "class Processes:\n    pass\n")
        with patch.object(Path, "read_text", return_value=source):
            violations = scan.find_violations((scripts / "acceptance" / "private_cli" / "capture.py",))
        self.assertEqual(
            {item.kind for item in violations},
            {"recursive-removal", "subprocess-removal", "duplicate-process-owner"})


if __name__ == "__main__":
    unittest.main()
