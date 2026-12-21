"""Recovered absence cannot stand in for successful inspection."""

from pathlib import Path
import unittest
from unittest.mock import patch

from scripts.acceptance.evidence.validation import AcceptanceFailure
from scripts.acceptance.inspections.result_policy import _validate_inspection_verdict
from scripts.acceptance.lifetime.tests.termination import TerminationFixture


class InspectionVerdictTests(TerminationFixture):
    def test_recovered_absence_cannot_be_projected_as_inspection_success(self):
        result: dict[str, object] = {"reason": "eligible"}
        completion: dict[str, object] = {"native_exit": "successful-exit"}
        lifetime = {"worker_wait": {"result": "absent"}, "termination": self.termination()}
        with patch.object(Path, "open", side_effect=AssertionError("unexpected I/O")):
            with self.assertRaisesRegex(AcceptanceFailure, "successful inspection proof is incomplete"):
                _validate_inspection_verdict(
                    allow_failure=False, authority={"mode": "guardian"}, completion=completion, deadline=self.deadline,
                    historical_aborted=False, managed_lifetime=lifetime, managed_worker_succeeded=False,
                    observation=None, ordinary_matches=True, result=result, standalone=False, task=self.task)
            lifetime["worker_wait"] = {"result": "success"}
            _validate_inspection_verdict(
                allow_failure=False, authority={"mode": "guardian"}, completion=completion, deadline=self.deadline,
                historical_aborted=False, managed_lifetime=lifetime, managed_worker_succeeded=True, observation=None,
                ordinary_matches=True, result=result, standalone=False, task=self.task)


if __name__ == "__main__":
    unittest.main()
