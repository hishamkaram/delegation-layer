"""Guard recursive removal and ownership registration."""

import unittest

from scripts.maintainability.ownership.tests.fixture import SourceFixture


class DirectoryRuleTests(SourceFixture):
    def test_recursive_removal_is_rejected(self):
        violations = self.violations("import shutil\nshutil.rmtree(root)\n")
        self.assertEqual([item.kind for item in violations], ["recursive-removal"])

    def test_recursive_os_directory_removal_and_alias_are_rejected(self):
        for source in ("import os\nos.removedirs(root)\n",
                       "from os import removedirs as remove\nremove(root)\n"):
            with self.subTest(source=source):
                violations = self.violations(source)
                self.assertEqual([item.kind for item in violations], ["recursive-removal"])

    def test_imported_removal_alias_is_rejected(self):
        violations = self.violations(
            "from shutil import rmtree as remove_tree\nremove_tree(root)\n")
        self.assertEqual([item.kind for item in violations], ["recursive-removal"])

    def test_qualified_module_alias_is_rejected(self):
        violations = self.violations(
            "import shutil as filesystem\nfilesystem.rmtree(root)\n")
        self.assertEqual([item.kind for item in violations], ["recursive-removal"])

    def test_local_removal_assignment_alias_is_rejected(self):
        violations = self.violations(
            "import shutil\n"
            "remove_tree = shutil.rmtree\n"
            "remove_tree(root)\n")
        self.assertEqual([item.kind for item in violations], ["recursive-removal"])

    def test_direct_rmdir_is_rejected_outside_the_shared_owner(self):
        violations = self.violations("import os\nos.rmdir(root)\npath.rmdir()\n")
        self.assertEqual(
            [item.kind for item in violations], ["recursive-removal", "recursive-removal"])

    def test_register_is_rejected_but_unrelated_register_is_allowed(self):
        violations = self.violations(
            "from scripts.acceptance.directories.operations import DirectoryOwner\n"
            "owner = DirectoryOwner()\nowner.register('root', path, parent)\n"
            "poller.register(fd)\n")
        self.assertEqual([item.kind for item in violations], ["legacy-register"])

    def test_direct_directory_owner_register_is_rejected(self):
        violations = self.violations("DirectoryOwner.register(path)\n")
        self.assertEqual([item.kind for item in violations], ["legacy-register"])

    def test_aliased_directory_owner_register_is_rejected(self):
        violations = self.violations(
            "from scripts.acceptance.directories.operations import DirectoryOwner as Owner\n"
            "Owner.register(path)\n")
        self.assertEqual([item.kind for item in violations], ["legacy-register"])

    def test_literal_recursive_rm_subprocess_is_rejected(self):
        violations = self.violations(
            "import subprocess as process\n"
            "process.run(['/bin/rm', '-rf', str(root)])\n")
        self.assertEqual(
            [item.kind for item in violations], ["direct-process-owner", "subprocess-removal"])

    def test_literal_recursive_rm_options_are_rejected(self):
        violations = self.violations(
            "from subprocess import check_call as execute\n"
            "execute(('rm', '-r', '-f', target))\n")
        self.assertEqual(
            [item.kind for item in violations], ["direct-process-owner", "subprocess-removal"])

    def test_uppercase_recursive_option_in_short_group_is_rejected(self):
        violations = self.violations(
            "import subprocess\n"
            "subprocess.run(['/bin/rm', '-Rf', target])\n")
        self.assertEqual(
            [item.kind for item in violations], ["direct-process-owner", "subprocess-removal"])

    def test_dynamic_or_shell_removal_is_left_unclassified(self):
        violations = self.violations(
            "import subprocess\n"
            "command = ['rm', '-rf', str(root)]\n"
            "subprocess.run(command)\n"
            "subprocess.run('rm -rf ' + str(root), shell=True)\n"
            "program = 'rm'\n"
            "subprocess.run([program, '-rf', str(root)])\n")
        # Removal stays unclassified; every raw child still needs the shared owner.
        self.assertEqual([item.kind for item in violations], ["direct-process-owner"] * 3)


if __name__ == "__main__":
    unittest.main()
