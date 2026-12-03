"""Task budget labels own zero semantics; auxiliary workspace budgets stay finite."""

from __future__ import annotations

from copy import deepcopy
import unittest

from scripts.acceptance.evidence.digests import sha
from scripts.acceptance.evidence.files import read_json, write_json
from scripts.acceptance.evidence.validation import AcceptanceFailure
from scripts.acceptance.inspections.tests.fixtures import InspectionFixture, ROOT, TASK
from scripts.acceptance.tasks.specification import _canonical_task_bytes, _validate_task_record
from scripts.acceptance.testing.record_fixtures import object_at


class TaskBudgetContractTests(unittest.TestCase):
    def task(self) -> dict[str, object]:
        return {"schema_version": 1, "root_id": ROOT, "task_id": TASK,
                "provider": "fixture:test", "mode": "read-only", "canonical_cwd": "/workspace",
                "requested_config": {"permission": "read-only", "budget": "1s"},
                "budget_nanos": 1_000_000_000, "brief_sha256": "c" * 64, "brief_length": 1}

    def test_finite_bytes_and_explicit_unlimited_projection_follow_the_producer(self):
        # Handwritten from TaskRecord field order and configuration.go's
        # requested_config.budget authority; no provider-start marker belongs here.
        expected = (b'{"schema_version":1,"root_id":"' + ROOT.encode() + b'","task_id":"' + TASK.encode() +
                    b'","provider":"fixture:test","mode":"read-only","canonical_cwd":"/workspace",' +
                    b'"requested_config":{"permission":"read-only","budget":"1s"},' +
                    b'"budget_nanos":1000000000,"brief_sha256":"' + b'c' * 64 + b'","brief_length":1}\n')
        finite = self.task()
        self.assertEqual(_canonical_task_bytes(finite), expected)
        self.assertEqual(_validate_task_record(finite, ROOT, TASK, "task"), sha(expected))
        unlimited = deepcopy(finite)
        object_at(unlimited, "requested_config")["budget"] = "unlimited"
        unlimited["budget_nanos"] = 0
        expected_unlimited = expected.replace(b'"budget":"1s"', b'"budget":"unlimited"').replace(
            b'"budget_nanos":1000000000', b'"budget_nanos":0')
        self.assertEqual(_canonical_task_bytes(unlimited), expected_unlimited)
        self.assertEqual(_validate_task_record(unlimited, ROOT, TASK, "task"), sha(expected_unlimited))

    def test_zero_needs_exact_unlimited_label_and_positive_cannot_claim_unlimited(self):
        for label, nanos in (("1s", 0), (None, 0), ("Unlimited", 0), ("unlimited ", 0),
                             ("unlimited", 1), ("unlimited", False), ("unlimited", 0.0),
                             ("unlimited", None), ("1s", True), ("1s", -1), ("1s", 1 << 63)):
            task = self.task()
            if label is None:
                object_at(task, "requested_config").pop("budget")
            else:
                object_at(task, "requested_config")["budget"] = label
            task["budget_nanos"] = nanos
            with self.subTest(label=label, nanos=nanos), self.assertRaises(AcceptanceFailure):
                _validate_task_record(task, ROOT, TASK, "task")
        legacy = self.task()
        object_at(legacy, "requested_config").pop("budget")
        self.assertEqual(_validate_task_record(legacy, ROOT, TASK, "task"), sha(_canonical_task_bytes(legacy)))
        task = self.task()
        task["budget_unlimited"] = True
        with self.assertRaisesRegex(AcceptanceFailure, "unknown or missing fields"):
            _validate_task_record(task, ROOT, TASK, "task")

    def test_unlimited_task_never_makes_the_workspace_helper_budget_unlimited(self):
        task = self.task()
        object_at(task, "requested_config")["budget"] = "unlimited"
        task["budget_nanos"] = 0
        task["workspace"] = {"id": "d" * 32, "reservation": 1,
                             "request_sha256": "e" * 64, "budget_nanos": 1_000_000_000}
        self.assertEqual(_validate_task_record(task, ROOT, TASK, "task"), sha(_canonical_task_bytes(task)))
        for nanos in (0, False, -1, 1 << 63):
            object_at(task, "workspace")["budget_nanos"] = nanos
            with self.subTest(nanos=nanos), self.assertRaisesRegex(AcceptanceFailure, "workspace.*budget_nanos"):
                _validate_task_record(task, ROOT, TASK, "task")


class UnlimitedAdmissionConsumerTests(unittest.TestCase):
    def test_closed_unlimited_ordinary_task_reaches_failure_queue_validation(self):
        # This is the real durable reader/queue consumer over a finite filesystem
        # fixture, not evidence that a native provider or managed process ran.
        fixture = InspectionFixture(self)
        directory = fixture.ordinary_only_admission()
        task = read_json(directory / "task.json")
        object_at(task, "requested_config")["budget"] = "unlimited"
        task["budget_nanos"] = 0
        encoded = _canonical_task_bytes(task)
        (directory / "task.json").write_bytes(encoded)
        meta = read_json(directory / "meta.json")
        meta.update(spec_sha256=sha(encoded), requested_config=task["requested_config"])
        write_json(directory / "meta.json", meta, replace=True)
        for name in ("submit.json", "supervisor.ref.json"):
            record = read_json(directory / name)
            record["spec_sha256"] = sha(encoded)
            write_json(directory / name, record, replace=True)
        fixture.rebind_ordinary_metadata(directory)
        admitted = fixture.ops._durable_ordinary_admission(TASK, None)
        self.assertIsNotNone(admitted)
        if admitted is None:
            self.fail("unlimited ordinary task did not retain its admission")
        self.assertEqual((admitted["task_id"], admitted["numeric_task_id"]), (TASK, 7))
        status = fixture.ordinary_only_status(result={"Failed": 17})
        self.assertTrue(fixture.ops.failure_queue_finished(status))
        object_at(status, "tasks", "7")["label"] = "foreign-task"
        self.assertFalse(fixture.ops.failure_queue_finished(status))


if __name__ == "__main__":
    unittest.main()
