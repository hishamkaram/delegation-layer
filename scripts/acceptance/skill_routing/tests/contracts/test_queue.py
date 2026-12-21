"""Queue root evidence required for nested shutdown."""

import unittest
from unittest.mock import patch, Mock
from scripts.acceptance.skill_routing import finalization as routing_finalization
from scripts.acceptance.skill_routing import records as routing_records
from scripts.acceptance.skill_routing import supervisor as routing_supervisor
from scripts.acceptance.testing.resources import DirectoryPinOwner
from scripts.acceptance.skill_routing.tests.contracts.fixture import RoutingCase


class QueueTests(RoutingCase):
    def closure_owner(self, name="guard", *, initialized=True):
        owner = object.__new__(routing_supervisor.AttemptSupervisor)
        owner.run = self.root / name
        owner.run.mkdir()
        state = self.root / (name + "-state")
        state.mkdir()
        if initialized:
            routing_records.write_json(state / "root.json", {
                "schema_version": 1, "root_id": "a" * 32, "created_at": "2026-10-13T00:00:00Z"})
        owner.delegate_state_roots = {state}
        owner.nested_lifetime_closure = None
        owner.processes = Mock(entries=[])
        owner.daemon = Mock()
        owner.control = Mock()
        return owner, state

    def test_queue_labels_accept_only_canonical_validated_owned_root_ids(self):
        owner, state = self.closure_owner()
        labels = [None, "harness", "delegate:" + "a" * 32 + ":" + "b" * 32,
                  "delegation-inspection-" + "a" * 32 + "-" + "c" * 32]
        snapshot = Mock()
        snapshot.json.return_value = {
            "tasks": {str(index): {"label": label, "status": {"Done": {}}} for index, label in enumerate(labels)}}
        owner.control.side_effect = [Mock(), snapshot, Mock()]
        owner.close()
        result = owner.nested_lifetime_closure
        self.assertEqual(result["roots"], [{"path": str(state), "root_id": "a" * 32,
                                          "task_count": 0, "inspection_count": 0}])
        self.assertEqual([call.args for call in owner.control.call_args_list],
                         [("pause", "--all", "--wait"), ("status", "--json"), ("shutdown",)])
        owner.daemon.wait.assert_called_once_with(30, expected=0)

    def test_queue_guard_uses_validator_result_instead_of_unvalidated_record(self):
        owner, _ = self.closure_owner()
        validated = {"root_id": "b" * 32, "tasks": {}, "inspections": {}}
        with patch.object(routing_supervisor, "validate_managed_lifetime_closure", return_value=validated) as validate:
            result = owner.authorize_nested_lifetime_closure(snapshot={
                "tasks": {"7": {"label": "delegate:" + "b" * 32 + ":" + "c" * 32}}})
        validate.assert_called_once()
        self.assertEqual(result["roots"][0]["root_id"], validated["root_id"])

    def test_queue_guard_rejects_foreign_roots_including_empty_owned_root(self):
        for index, (initialized, inspection) in enumerate(((False, False), (False, True), (True, False), (True, True))):
            with self.subTest(initialized=initialized, inspection=inspection):
                owner, state = self.closure_owner(str(index), initialized=initialized)
                label = ("delegation-inspection-" + "b" * 32 + "-" + "c" * 32 if inspection else
                         "delegate:" + "b" * 32 + ":" + "c" * 32)
                with self.assertRaisesRegex(ValueError, "unowned Delegate label"):
                    owner.authorize_nested_lifetime_closure(snapshot={"tasks": {"7": {"label": label}}})
                self.assertEqual(routing_records.read_json(owner.run / "nested-lifetime-closure.json")["status"], "failed")
                self.assertIsNone(owner.nested_lifetime_closure)
                self.assertTrue(state.exists())

    def test_queue_guard_records_malformed_snapshot_failures(self):
        snapshots = [None, [], {}, {"tasks": []}, {"tasks": {"7": None}}, {"tasks": {"7": {}}},
                     {"tasks": {"7": {"label": False}}}, {"tasks": {"7": {"label": "delegate:bad"}}},
                     {"tasks": {"7": {"label": "delegation-inspection-" + "a" * 32 + ":" + "c" * 32}}}]
        for index, snapshot in enumerate(snapshots):
            with self.subTest(snapshot=snapshot):
                owner, _ = self.closure_owner(str(index))
                with self.assertRaisesRegex(ValueError, "private queue"):
                    owner.authorize_nested_lifetime_closure(snapshot=snapshot)
                self.assertEqual(routing_records.read_json(owner.run / "nested-lifetime-closure.json")["status"], "failed")
                self.assertIsNone(owner.nested_lifetime_closure)

    def test_queue_guard_does_not_replace_canonical_root_validation(self):
        owner, state = self.closure_owner()
        record = state / "root.json"
        record.write_text('{"root_id":"' + "a" * 32 + '"}')
        with self.assertRaises(RuntimeError):
            owner.authorize_nested_lifetime_closure(snapshot={"tasks": {}})
        self.assertEqual(routing_records.read_json(owner.run / "nested-lifetime-closure.json")["status"], "failed")
        self.assertIsNone(owner.nested_lifetime_closure)

    def test_queue_guard_skips_snapshot_when_daemon_never_started(self):
        owner, _ = self.closure_owner(initialized=False)
        owner.daemon = None
        owner.close()
        self.assertEqual(owner.nested_lifetime_closure, {"status": "closed", "roots": []})
        owner.control.assert_not_called()

    def test_absolute_candidate_queue_bypass_retains_fixture_and_blocks_shutdown(self):
        owner, state = self.closure_owner(initialized=False)
        ownership = DirectoryPinOwner(self)
        ownership.adopt_created("Delegate state", state, self.root)
        fixture = ownership.create("routing fixture", owner.run / "fixture", owner.run).directory
        snapshot = Mock()
        snapshot.json.return_value = {"tasks": {"7": {
            "label": "delegate:" + "b" * 32 + ":" + "c" * 32, "status": {"Done": {}},
            "original_command": str(self.candidate) + " dispatch --auto"}}}
        owner.control.side_effect = [Mock(), snapshot]
        receipt = {"status": "unreviewed"}
        routing_finalization._finalize_routing_attempt(owner.run, owner, ownership, receipt)
        self.assertEqual(receipt["reason"], "supervisor_cleanup_unproven")
        self.assertEqual(routing_records.read_json(owner.run / "nested-lifetime-closure.json")["status"], "failed")
        self.assertEqual(routing_records.read_json(owner.run / "cleanup.json")["status"], "retained")
        self.assertTrue(state.exists() and fixture.exists())
        self.assertEqual([call.args for call in owner.control.call_args_list],
                         [("pause", "--all", "--wait"), ("status", "--json")])
        owner.daemon.wait.assert_not_called()
        self.assertFalse((owner.run / "supervisor-closed.json").exists())


if __name__ == "__main__":
    unittest.main()
