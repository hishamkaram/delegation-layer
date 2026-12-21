"""Closure requires matching identity and worker exit evidence."""

from copy import deepcopy
from pathlib import Path
import unittest
from unittest.mock import patch

from scripts.acceptance.evidence.validation import AcceptanceFailure
from scripts.acceptance.lifetime.policy import _validate_lifetime_termination
from scripts.acceptance.lifetime.tests.termination import TerminationFixture


class LifetimeTerminationTests(TerminationFixture):
    def validate_termination(self, record, wait):
        return _validate_lifetime_termination(
            evidence="ordinary task", launches=[], recovered=False, registration_created=self.created,
            registration_digest=self.registration,
            root=self.root, task=self.task, termination=record, wait=wait)

    def test_previous_boot_closure_does_not_invent_a_native_wait(self):
        with patch.object(Path, "open", side_effect=AssertionError("unexpected I/O")):
            self.validate_termination(self.termination("previous-boot"), None)
            with self.assertRaisesRegex(AcceptanceFailure, "worker Wait is missing"):
                self.validate_termination(self.termination(), None)

    def test_termination_rejects_changed_launches_and_nonempty_scope(self):
        record = self.termination()
        changes = (("launch_count", 1), ("launch_set_sha256", "d" * 64),
                   ("scope_empty", False))
        for key, value in changes:
            with self.subTest(key=key):
                changed = deepcopy(record)
                changed[key] = value
                with self.assertRaisesRegex(AcceptanceFailure, "termination binding mismatch"):
                    self.validate_termination(changed, {"result": "success"})

    def test_malformed_termination_cause_is_an_evidence_failure(self):
        for cause in ([], {}, None):
            with self.subTest(cause=cause):
                with self.assertRaisesRegex(AcceptanceFailure, "termination binding mismatch"):
                    self.validate_termination(self.termination(cause), {"result": "success"})

    def test_output_silence_closure_keeps_wait_and_identity_requirements(self):
        record = self.termination("output-silence")
        self.validate_termination(record, {"result": "success"})
        with self.assertRaisesRegex(AcceptanceFailure, "worker Wait is missing"):
            self.validate_termination(record, None)
        changes = (("root_id", "d" * 32), ("task_id", "d" * 32),
                   ("registration_sha256", "d" * 64), ("launch_count", 1),
                   ("launch_set_sha256", "d" * 64), ("scope_empty", False),
                   ("cause", "output_silence"), ("cause", "unknown"))
        for key, value in changes:
            with self.subTest(key=key, value=value):
                changed = deepcopy(record)
                changed[key] = value
                with self.assertRaisesRegex(AcceptanceFailure, "termination binding mismatch"):
                    self.validate_termination(changed, {"result": "success"})


if __name__ == "__main__":
    unittest.main()
