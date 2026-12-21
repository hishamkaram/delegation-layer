"""Check process factories, aliases and direct child creation."""

import unittest

from scripts.maintainability.ownership import catalog
from scripts.maintainability.ownership.tests.fixture import SourceFixture


class ProcessRuleTests(SourceFixture):
    def test_process_capture_requires_one_caller_owner(self):
        violations = self.violations(
            "processes = Processes(output / 'processes')\n"
            "owner.adopt_created('raw process captures', output / 'processes', output)\n")
        self.assertEqual([item.kind for item in violations], ["process-capture-owner"])

    def test_aliased_process_capture_requires_one_caller_owner(self):
        violations = self.violations(
            "from scripts.acceptance.processes.operations import Processes as OwnedProcesses\n"
            "processes = OwnedProcesses(output / 'processes')\n")
        self.assertEqual([item.kind for item in violations], ["process-capture-owner"])

    def test_process_constructor_alias_cannot_bypass_owner_requirement(self):
        violations = self.violations(
            "from scripts.acceptance.processes.operations import Processes\n"
            "ProcessFactory = Processes\n"
            "processes = ProcessFactory(output / 'processes')\n")
        self.assertEqual([item.kind for item in violations], ["process-capture-owner"])

    def test_chained_process_constructor_alias_cannot_bypass_owner_requirement(self):
        violations = self.violations(
            "from scripts.acceptance.processes.operations import Processes\n"
            "First = Processes\n"
            "Second = First\n"
            "processes = Second(output / 'processes')\n")
        self.assertEqual([item.kind for item in violations], ["process-capture-owner"])

    def test_partial_process_factory_requires_owner_or_capture_root(self):
        violations = self.violations(
            "from functools import partial\n"
            "from scripts.acceptance.processes.operations import Processes\n"
            "ProcessBook = partial(Processes, stdout_capture_factory=factory)\n")
        self.assertEqual([item.kind for item in violations], ["process-capture-owner"])

    def test_partial_process_factory_with_owner_is_allowed_through_alias(self):
        violations = self.violations(
            "from functools import partial as make_factory\n"
            "from scripts.acceptance.processes.operations import Processes as P\n"
            "ProcessBook = make_factory(P, owner=owner)\n"
            "processes = ProcessBook(output / 'processes')\n")
        self.assertEqual(violations, ())

    def test_local_partial_alias_retains_process_owner_validation(self):
        violations = self.violations(
            "import functools\n"
            "from scripts.acceptance.directories import operations as directory\n"
            "from scripts.acceptance.processes import operations as process\n"
            "make_factory = functools.partial\n"
            "process_factory = process.Processes\n"
            "ProcessBook = make_factory(process_factory, stdout_capture_factory=factory)\n")
        self.assertEqual([item.kind for item in violations], ["process-capture-owner"])

    def test_direct_and_aliased_popen_are_rejected(self):
        violations = self.violations(
            "import subprocess as process\n"
            "from subprocess import Popen as spawn\n"
            "process.Popen(command)\n"
            "spawn(command)\n")
        self.assertEqual(
            [item.kind for item in violations], ["direct-process-owner", "direct-process-owner"])

    def test_local_popen_assignment_alias_is_rejected(self):
        violations = self.violations(
            "import subprocess\n"
            "spawn = subprocess.Popen\n"
            "spawn(command)\n")
        self.assertEqual([item.kind for item in violations], ["direct-process-owner"])

    def test_process_capture_accepts_owner_or_existing_token(self):
        violations = self.violations(
            "first = Processes(path, owner=ownership)\n"
            "second = Processes(path, capture_root=token)\n")
        self.assertEqual(violations, ())

    def test_every_canonical_subprocess_api_and_its_aliases_are_rejected(self):
        for api in sorted(catalog.SUBPROCESS_APIS):
            with self.subTest(api=api):
                violations = self.violations(f"import subprocess\nsubprocess.{api}(argv)\n")
                self.assertEqual([item.kind for item in violations], ["direct-process-owner"])
        for source in (
            "import subprocess as sp\nsp.run(argv)\n",
            "from subprocess import run\nrun(argv)\n",
            "from subprocess import run as execute\nexecute(argv)\n",
            "import subprocess\nexecute = subprocess.run\nagain = execute\nagain(argv)\n",
            "from subprocess import check_output as read\nalias = read\nalias(argv)\n",
        ):
            with self.subTest(source=source):
                self.assertEqual(
                    [item.kind for item in self.violations(source)], ["direct-process-owner"])


if __name__ == "__main__":
    unittest.main()
