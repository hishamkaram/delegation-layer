"""Selection identity and evidence required to summarize a routing attempt."""

import unittest
import json
from unittest.mock import patch
from scripts.acceptance.skill_routing import records as routing_records
from scripts.acceptance.skill_routing import summary as routing_summary
import shutil
from scripts.acceptance.skill_routing.tests.contracts.fixture import RoutingCase


class SummaryTests(RoutingCase):
    def test_missing_and_unreviewed_attempts_never_pass(self):
        self.assertEqual(routing_summary.summarize(output=self.root, cases=[self.case], repetitions=1, harness="codex")["status"], "blocked")
        self.receipt()
        self.assertEqual(routing_summary.summarize(output=self.root, cases=[self.case], repetitions=1, harness="codex")["status"], "blocked")

    def test_required_repetitions_cannot_be_hidden(self):
        run = self.receipt()
        self.judgment(run)
        self.assertEqual(routing_summary.summarize(output=self.root, cases=[self.case], repetitions=1, harness="codex")["status"], "passed")
        self.assertEqual(routing_summary.summarize(output=self.root, cases=[self.case], repetitions=3, harness="codex")["status"], "blocked")

    def test_failure_is_not_neutralized_by_missing_attempts(self):
        self.judgment(self.receipt(), "failed")
        self.assertEqual(routing_summary.summarize(output=self.root, cases=[self.case], repetitions=3, harness="codex")["status"], "failed")

    def test_changed_transcript_and_stale_judgment_are_rejected(self):
        run = self.receipt()
        self.judgment(run)
        (run / "stdout.txt").write_text('changed')
        with self.assertRaisesRegex(ValueError, "changed transcript"):
            routing_summary.summarize(output=self.root, cases=[self.case], repetitions=1, harness="codex")
        receipt = routing_records.read_json(run / "receipt.json")
        receipt["new_field"] = True
        (run / "receipt.json").write_text(json.dumps(receipt))
        with self.assertRaisesRegex(ValueError, "stale judgment"):
            routing_summary.summarize(output=self.root, cases=[self.case], repetitions=1, harness="codex")

    def test_wrong_harness_or_case_cannot_reuse_a_receipt(self):
        self.judgment(self.receipt())
        with self.assertRaisesRegex(ValueError, "receipt selection mismatch"):
            routing_summary.summarize(output=self.root, cases=[self.case], repetitions=1, harness="claude")
        with self.assertRaisesRegex(ValueError, "receipt selection mismatch"):
            routing_summary.summarize(output=self.root, cases=[dict(self.case, prompt="Different task")], repetitions=1,
                harness="codex")

    def test_wrong_mode_model_or_candidate_is_rejected(self):
        self.judgment(self.receipt())
        for options in ({"mode": "routing"}, {"model": "different"}, {"budget": 99}):
            with self.assertRaisesRegex(ValueError, "receipt selection mismatch"):
                routing_summary.summarize(output=self.root, cases=[self.case], repetitions=1, harness="codex", **options)
        with patch.object(routing_summary, "candidate_digests", return_value={"changed": "hash"}):
            with self.assertRaisesRegex(ValueError, "receipt selection mismatch"):
                routing_summary.summarize(output=self.root, cases=[self.case], repetitions=1, harness="codex")

    def test_legacy_optional_harness_version_does_not_change_receipt_reading(self):
        run = self.receipt()
        receipt = routing_records.read_json(run / "receipt.json")
        receipt["harness_version"] = "historical optional release"
        (run / "receipt.json").write_text(json.dumps(receipt))
        self.judgment(run)
        original = (run / "receipt.json").read_bytes()
        self.assertEqual(routing_summary.summarize(output=self.root, cases=[self.case], repetitions=1,
                                        harness="codex")["status"], "passed")
        self.assertEqual((run / "receipt.json").read_bytes(), original)

    def test_hook_and_binary_receipts_cannot_masquerade_as_other_modes(self):
        self.judgment(self.receipt())
        with self.assertRaisesRegex(ValueError, "receipt selection mismatch"):
            routing_summary.summarize(output=self.root, cases=[self.case], repetitions=1, harness="codex", routing_context=True)
        binary = self.root / "candidate-delegate"
        binary.write_text("candidate bytes")
        with self.assertRaisesRegex(ValueError, "receipt selection mismatch"):
            routing_summary.summarize(output=self.root, cases=[self.case], repetitions=1, harness="codex", delegate_bin=binary)

    def test_copied_receipt_is_not_an_independent_repetition(self):
        run = self.receipt()
        self.judgment(run)
        shutil.copytree(run, self.root / "review-2")
        with self.assertRaisesRegex(ValueError, "receipt selection mismatch"):
            routing_summary.summarize(output=self.root, cases=[self.case], repetitions=2, harness="codex")

    def test_changed_fixture_scenario_cannot_reuse_a_routing_receipt(self):
        case = dict(self.case, name="recovery", fixture_scenario="recoverable-rejection")
        run = self.receipt(case, mode="routing", fixture_scenario="recoverable-rejection")
        self.judgment(run)
        changed = dict(case, fixture_scenario="still-rejected-recheck")
        with self.assertRaisesRegex(ValueError, "receipt selection mismatch"):
            routing_summary.summarize(output=self.root, cases=[changed], repetitions=1, harness="codex", mode="routing")

    def test_changed_team_fixture_cannot_reuse_routing_evidence(self):
        case = dict(self.case, name="teams-review", team_scenario="default")
        run = self.receipt(case, mode="routing")
        self.judgment(run)
        with self.assertRaisesRegex(ValueError, "receipt selection mismatch"):
            routing_summary.summarize(output=self.root, cases=[dict(case, team_scenario="empty")], repetitions=1,
                           harness="codex", mode="routing")


if __name__ == "__main__":
    unittest.main()
