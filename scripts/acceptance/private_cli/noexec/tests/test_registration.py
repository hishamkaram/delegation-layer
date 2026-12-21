"""Require unplaced registrations in both namespaces."""

import unittest

from scripts.acceptance.testing.record_fixtures import object_at
from scripts.acceptance.private_cli.noexec import registration as noexec_state
from scripts.acceptance.private_cli.noexec.tests.identities import INSPECTION, OTHER_TASK, POOL_A, TASK


class UnplacedRegistrationTests(unittest.TestCase):
    def setUp(self):
        self.closures: dict[str, object] = {
            "tasks": {TASK: {"registration": {"scope_kind": "process-group"}}},
            "inspections": {INSPECTION: {"registration": {"scope_kind": "process-group"}}},
        }

    def test_each_registered_task_and_inspection_is_reported(self):
        object_at(self.closures, "tasks")[OTHER_TASK] = {"registration": {"scope_kind": "process-group"}}
        self.assertEqual(noexec_state.require_unplaced_registrations(self.closures),
                         {"tasks": sorted([TASK, OTHER_TASK]), "inspections": [INSPECTION]})

    def test_any_present_placement_in_either_namespace_is_refused(self):
        for kind, identity in (("tasks", TASK), ("inspections", INSPECTION)):
            registration = object_at(self.closures, kind, identity, "registration")
            for value in (None, {}, "", {"version": 1, "pool_id": POOL_A, "pool_root": "/pool"}):
                with self.subTest(kind=kind, value=value):
                    registration["custody_placement"] = value
                    with self.assertRaisesRegex(RuntimeError, "registration contains custody placement"):
                        noexec_state.require_unplaced_registrations(self.closures)
            del registration["custody_placement"]

    def test_another_valid_registration_cannot_vouch_for_a_placed_one(self):
        object_at(self.closures, "tasks")[OTHER_TASK] = {"registration": {"custody_placement": None}}
        with self.assertRaisesRegex(RuntimeError, "task " + OTHER_TASK):
            noexec_state.require_unplaced_registrations(self.closures)

    def test_genuinely_unregistered_rows_are_skipped(self):
        for kind in ("tasks", "inspections"):
            object_at(self.closures, kind)[OTHER_TASK] = {"registration": None}
            object_at(self.closures, kind)["unlaunched"] = {}
        self.assertEqual(noexec_state.require_unplaced_registrations(self.closures),
                         {"tasks": [TASK], "inspections": [INSPECTION]})

    def test_each_namespace_needs_at_least_one_registration(self):
        for kind in ("tasks", "inspections"):
            original = self.closures[kind]
            for rows in ({}, {OTHER_TASK: {"registration": None}}, {OTHER_TASK: {}}):
                with self.subTest(kind=kind, rows=rows):
                    self.closures[kind] = rows
                    with self.assertRaisesRegex(RuntimeError, "no " + kind + " lifetime registration"):
                        noexec_state.require_unplaced_registrations(self.closures)
            self.closures[kind] = original

    def test_missing_or_malformed_proof_members_are_refused(self):
        for value in (None, [], {}, {"tasks": self.closures["tasks"]},
                      {"tasks": [], "inspections": self.closures["inspections"]},
                      {"tasks": {TASK: None}, "inspections": self.closures["inspections"]},
                      {"tasks": {TASK: {"registration": []}}, "inspections": self.closures["inspections"]}):
            with self.subTest(value=value), self.assertRaises(RuntimeError):
                noexec_state.require_unplaced_registrations(value)


if __name__ == "__main__":
    unittest.main()
