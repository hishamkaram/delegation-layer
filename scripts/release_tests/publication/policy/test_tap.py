"""Tap formula delivery and conflict decisions."""

from __future__ import annotations

from pathlib import Path
import sys
import unittest

if __package__ in (None, ""):
    sys.path.insert(0, str(Path(__file__).resolve().parents[4]))

from scripts.release_verification.publication.contract import Absent
from scripts.release_verification.publication.contract import Delivery
from scripts.release_verification.publication.formula import TapFormula
from scripts.release_verification.publication.formula import decide_tap
from scripts.release_verification.published.skill import git_blob_sha
from scripts.release_tests.publication.policy.fixture import FORMULA, payload_files, manifest_for, ContractCase


class TapDecisionTests(ContractCase):
    FORMULA_BYTES = payload_files()[FORMULA]
    MANIFEST = manifest_for(payload_files())

    def decide(self, observed, formula: bytes | None = None):
        return decide_tap(manifest=self.MANIFEST, formula=self.FORMULA_BYTES if formula is None else formula,
                          observed=observed)

    def tap(self, content: bytes) -> TapFormula:
        return TapFormula(content=content, blob_sha=git_blob_sha(content))

    def test_absent_formula_is_created(self):
        plan = self.decide(Absent.ABSENT)
        self.assertEqual((plan.action, plan.base_blob_sha), (Delivery.ACT, None))

    def test_exact_formula_bytes_are_skipped(self):
        self.assertIs(self.decide(self.tap(self.FORMULA_BYTES)).action, Delivery.SKIP)

    def test_previous_formula_is_replaced_only_from_its_observed_blob(self):
        previous = b"class DelegationLayer < Formula\n  version \"0.1.36\"\nend\n"
        plan = self.decide(self.tap(previous))
        self.assertEqual((plan.action, plan.base_blob_sha), (Delivery.ACT, git_blob_sha(previous)))

    def test_formula_that_is_not_the_candidate_payload_is_refused(self):
        rendered = b"class DelegationLayer < Formula\nend\n"
        self.assertCode("candidate_formula_digest_mismatch", self.decide, self.tap(rendered), rendered)

    def test_observation_with_a_foreign_blob_name_is_refused(self):
        self.assertCode("candidate_tap_observation_invalid", TapFormula, content=self.FORMULA_BYTES,
                        blob_sha=git_blob_sha(b"other\n"))


if __name__ == "__main__":
    unittest.main()
