"""Proof artifact upload and naming."""

from __future__ import annotations

from pathlib import Path
import sys
import unittest

if __package__ in (None, ""):
    sys.path.insert(0, str(Path(__file__).resolve().parents[4]))

from scripts.release_verification.publication.delivery import RECEIPT_NAME
from scripts.release_tests.publication.workflow.steps import PUBLISH_STEP, RECEIPT_STEP, conditions, workflow_step
from scripts.release_tests.publication.workflow.dispatch import SOURCE, mapping


OUTPUT_DIR = "distribution-publication"


class ReportArtifactTests(unittest.TestCase):
    def test_exactly_one_flat_receipt_is_uploaded_under_the_shared_name_always(self):
        step = workflow_step(SOURCE, RECEIPT_STEP)
        self.assertEqual([condition.strip() for condition in conditions(step, 8)], ["always()"])
        self.assertNotIn("continue-on-error", step)
        self.assertEqual(mapping(step, 10), {
            "name": "distribution-publication-${{ github.run_id }}-${{ github.run_attempt }}",
            "path": f"${{{{ runner.temp }}}}/{OUTPUT_DIR}/{RECEIPT_NAME}",
            "if-no-files-found": "ignore", "retention-days": "90"})
        self.assertIn(f'--output-dir "${{RUNNER_TEMP}}/{OUTPUT_DIR}"', workflow_step(SOURCE, PUBLISH_STEP))


if __name__ == "__main__":
    unittest.main()
