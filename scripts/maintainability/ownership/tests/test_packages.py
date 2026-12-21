"""Follow canonical package aliases and relative imports."""

from pathlib import Path
import unittest
from unittest.mock import patch

from scripts.maintainability.ownership import catalog, cli as verifier, scan


class CanonicalPackageOwnershipTests(unittest.TestCase):
    def violations(self, path: Path, source: str):
        with patch.object(Path, "read_text", return_value=source):
            return scan.find_violations((path,))

    def test_exact_operations_files_have_separate_process_and_directory_permissions(self):
        source = (
            "import os\nimport subprocess\n"
            "class Process:\n    pass\n"
            "class DirectoryOwner:\n    pass\n"
            "subprocess.Popen(argv)\nos.rmdir(root)\n")
        cases = (
            (catalog.PROCESS_OWNER, {"duplicate-directory-owner", "recursive-removal"}),
            (catalog.DIRECTORY_OWNER, {"duplicate-process-owner", "direct-process-owner"}),
            (catalog.DIRECTORY_JOURNAL,
             {"duplicate-process-owner", "duplicate-directory-owner", "direct-process-owner"}),
            (Path(verifier.__file__).resolve().parents[2] / "acceptance/private_cli/cli.py",
             {"duplicate-process-owner", "duplicate-directory-owner",
              "direct-process-owner", "recursive-removal"}),
        )
        for path, expected in cases:
            with self.subTest(path=path):
                self.assertEqual({item.kind for item in self.violations(path, source)}, expected)

    def test_operation_exceptions_do_not_allow_recursive_rm_or_missing_capture_owner(self):
        source = (
            "import subprocess\nsubprocess.run(['rm', '-rf', root])\n"
            "from scripts.acceptance.processes.operations import Processes\nProcesses(path)\n")
        cases = (
            (catalog.PROCESS_OWNER, {"subprocess-removal", "process-capture-owner"}),
            (catalog.DIRECTORY_OWNER,
             {"subprocess-removal", "process-capture-owner", "direct-process-owner"}),
            (catalog.DIRECTORY_JOURNAL,
             {"subprocess-removal", "process-capture-owner", "direct-process-owner"}),
        )
        for path, expected in cases:
            with self.subTest(path=path):
                self.assertEqual({item.kind for item in self.violations(path, source)}, expected)

    def test_neutral_nested_operations_filename_is_not_an_owner(self):
        source = "class DirectoryOwner:\n    pass\nimport os\nos.rmdir(root)\n"
        path = catalog.PROCESS_OWNER.parent / "nested" / "operations.py"
        self.assertEqual(
            {item.kind for item in self.violations(path, source)},
            {"duplicate-directory-owner", "recursive-removal"})

    def test_canonical_package_import_and_assignment_aliases_require_capture_owner(self):
        imports = (
            "from scripts.acceptance.processes.operations import Processes as P\n",
            "import scripts.acceptance.processes.operations as p\nP = p.Processes\n",
            "from scripts.acceptance.processes import operations as p\nP = p.Processes\n",
            "import scripts.acceptance.processes.operations\n"
            "P = scripts.acceptance.processes.operations.Processes\n",
        )
        path = catalog.PROCESS_OWNER.parent / "nested" / "neutral.py"
        canonical_imports = tuple(statement.replace("acceptance", "acceptance")
                                  for statement in imports)
        for statement in (*imports, *canonical_imports):
            with self.subTest(statement=statement):
                self.assertEqual(
                    [item.kind for item in self.violations(path, statement + "P(path)\n")],
                    ["process-capture-owner"])
                self.assertEqual(
                    self.violations(path, statement + "P(path, owner=owner)\n"), ())

    def test_canonical_directory_aliases_cannot_bypass_token_or_register_rules(self):
        source = (
            "from scripts.acceptance.directories import operations as directory\n"
            "Owner = directory.DirectoryOwner\nOwner.register(path)\n"
            "remove = directory.remove_owned_directory\nremove(path, parent)\n")
        path = catalog.DIRECTORY_OWNER.parent / "nested" / "neutral.py"
        for statement in (source, source.replace("acceptance", "acceptance")):
            with self.subTest(source=statement):
                self.assertEqual(
                    {item.kind for item in self.violations(path, statement)},
                    {"legacy-register", "path-only-removal"})

    def test_namespaced_owner_aliases_preserve_all_owner_requirements(self):
        imports = (
            "from scripts.acceptance.processes.operations import Processes as Factory\n",
            "import scripts.acceptance.processes.operations as process\nFactory = process.Processes\n",
            "from scripts.acceptance.processes import operations as process\nFactory = process.Processes\n",
            "import scripts.acceptance.processes.operations\n"
            "Factory = scripts.acceptance.processes.operations.Processes\n",
        )
        path = catalog.PROCESS_OWNER.parent / "nested" / "neutral.py"
        for statement in imports:
            with self.subTest(statement=statement):
                self.assertEqual(
                    [item.kind for item in self.violations(path, statement + "Factory(path)\n")],
                    ["process-capture-owner"])
                self.assertEqual(
                    self.violations(path, statement + "Factory(path, capture_root=token)\n"), ())
        source = (
            "from scripts.acceptance.directories.operations import DirectoryOwner as Owner\n"
            "from scripts.acceptance.directories.operations import remove_owned_directory as remove\n"
            "Owner.register(path)\nremove(path, parent)\n")
        self.assertEqual({item.kind for item in self.violations(path, source)},
                         {"legacy-register", "path-only-removal"})

    def test_relative_owner_imports_reject_alias_bypasses_and_accept_tokens(self):
        statements = (
            "from ..processes.operations import Processes as Factory\n",
            "from ..processes import operations as owner\nFactory = owner.Processes\n",
            "from .. import processes as owner\nFactory = owner.operations.Processes\n",
            "from ...acceptance.processes.operations import Processes as Factory\n",
        )
        path = catalog.PROCESS_OWNER.parent.parent / "nested" / "neutral.py"
        for statement in statements:
            with self.subTest(statement=statement):
                self.assertEqual(
                    [item.kind for item in self.violations(path, statement + "Alias = Factory\nAlias(path)\n")],
                    ["process-capture-owner"])
                self.assertEqual(
                    self.violations(path, statement + "Factory(path, capture_root=token)\n"), ())

    def test_relative_directory_aliases_keep_token_rules(self):
        sources = (
            "from ..directories import operations as owner\n"
            "Owner = owner.DirectoryOwner\nremove = owner.remove_owned_directory\n",
            "from .. import directories as owner\n"
            "Owner = owner.operations.DirectoryOwner\nremove = owner.operations.remove_owned_directory\n",
            "from ...acceptance.directories import operations as owner\n"
            "Owner = owner.DirectoryOwner\nremove = owner.remove_owned_directory\n",
        )
        path = catalog.DIRECTORY_OWNER.parent.parent / "nested" / "neutral.py"
        for source in sources:
            with self.subTest(source=source):
                self.assertEqual(
                    {item.kind for item in self.violations(path, source + "Owner.register(path)\nremove(path, parent)\n")},
                    {"legacy-register", "path-only-removal"})
                self.assertEqual(
                    self.violations(path, source + "owner = Owner()\nremove(token)\n"), ())

    def test_relative_imports_use_the_current_package_for_init_files(self):
        path = catalog.PROCESS_OWNER.parent.parent / "nested" / "__init__.py"
        source = "from ..processes.operations import Processes as Alias\nAlias(path)\n"
        self.assertEqual([item.kind for item in self.violations(path, source)],
                         ["process-capture-owner"])


if __name__ == "__main__":
    unittest.main()
