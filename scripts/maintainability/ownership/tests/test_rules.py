"""Validate the canonical owner pair against independent lifecycle definitions."""

import unittest

from scripts.maintainability.ownership import catalog, scan
from scripts.maintainability.ownership.tests.fixture import SourceFixture


class LifecycleRuleTests(SourceFixture):
    def test_qualified_owner_calls_are_allowed(self):
        violations = self.violations(
            "from scripts.acceptance.directories import operations as directory\n"
            "from scripts.acceptance.processes import operations as process\n"
            "owner = directory.DirectoryOwner()\n"
            "token = owner.create('root', path, parent)\n"
            "process.Processes(path, owner=owner)\n"
            "directory.remove_owned_directory(token)\n")
        self.assertEqual(violations, ())

    def test_canonical_lifecycle_owners_pass_the_gate(self):
        self.assertEqual(scan.find_violations(
            (catalog.DIRECTORY_OWNER, catalog.PROCESS_OWNER, catalog.CONTROL_OWNER)), ())

    def test_provider_cannot_define_a_second_process_lifecycle_owner(self):
        violations = self.violations("class ProcessBook:\n    pass\n")
        self.assertEqual([item.kind for item in violations], ["duplicate-process-owner"])


if __name__ == "__main__":
    unittest.main()
