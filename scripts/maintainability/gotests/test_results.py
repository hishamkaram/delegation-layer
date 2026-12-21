"""The CI stream must contain executed guards, including the fixture cases."""

import json
import unittest

from scripts.maintainability.gotests.results import verify


PACKAGE = "github.com/hishamkaram/delegation-layer/internal/architecture"


def suite(path, tests):
    package = f"github.com/hishamkaram/delegation-layer/{path}"
    for name in tests:
        for action in ("run", "pass"):
            yield json.dumps({"Package": package, "Action": action, "Test": name})
    yield json.dumps({"Package": package, "Action": "pass"})


def application():
    for path in ("internal/app", "internal/app/testsupport/nativecli"):
        yield from suite(path, ["TestGoroutineLeakGuard"])


def events(package=PACKAGE, fixture_action="pass"):
    for name in ("TestDurabilityArchitecture", "TestDurabilityArchitectureRegistryProblems",
                 "TestDurabilityArchitectureFixtures"):
        yield json.dumps({"Package": package, "Action": "run", "Test": name})
        action = fixture_action if name.endswith("Fixtures") else "pass"
        yield json.dumps({"Package": package, "Action": action, "Test": name})
    yield json.dumps({"Package": package, "Action": "pass"})
    yield from suite("internal/organization", ["TestPackageFamilies", "TestCohesionAndNativeVariants"])
    yield from suite("cmd/check-organization", ["TestCandidatePlacement"])


class GuardExecutionTests(unittest.TestCase):
    def test_requires_actual_guard_and_fixture_passes_in_their_package(self):
        verify(events(), "base")
        for records in ([], list(events())[:-1], events(fixture_action="skip"),
                        events("example.test/other"), list(events())[1:], list(events()) * 2,
                        [*events(), '{"Action":"fail","Package":"example.test/another"}']):
            with self.subTest(records=records), self.assertRaises(ValueError):
                verify(records, "base")

    def test_each_partition_proves_its_own_guards(self):
        verify(application(), "app")
        verify([*application(), *events()])
        for partition, records in (
            ("all", events()),
            ("all", application()),
            ("app", list(application())[:3]),
            ("app", list(application())[3:]),
            ("base", [event for event in events() if "/organization" not in event]),
            ("base", [event for event in events() if "TestCandidatePlacement" not in event]),
            ("unknown", events()),
        ):
            with self.subTest(partition=partition), self.assertRaises(ValueError):
                verify(records, partition)
