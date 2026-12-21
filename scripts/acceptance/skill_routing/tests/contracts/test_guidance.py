"""Migration advice and the routing suite split contract."""

import unittest
import json
from scripts.acceptance.skill_routing import pairs as routing_pairs
from scripts.acceptance.skill_routing import records as routing_records
from scripts.acceptance.skill_routing import source as routing_source
from scripts.acceptance.skill_routing.tests.contracts.fixture import RoutingCase


class RoutingTests(RoutingCase):
    def assert_migration_guidance_matches_contract(self):
        roots = (
            routing_source.SKILL,
            routing_source.REPO / "plugins/delegation-layer/skills/agent-integration",
        )
        for root in roots:
            skill = (root / "SKILL.md").read_text(encoding="utf-8")
            result_handling = (root / "references/result-handling.md").read_text(encoding="utf-8")
            result_handling_flat = " ".join(result_handling.split())
            continuation = (root / "references/continuation.md").read_text(encoding="utf-8")
            routing_rule = json.loads((root / "references/routing-rule.json").read_text(encoding="utf-8"))
            # The entry loads the shared decisions before observation; the
            # detailed exceptions belong to the packaged reference.
            self.assertLess(skill.index("references/result-handling.md#task-creation"),
                            skill.index("### 5. Observe and collect"))
            generic_stop = result_handling_flat.index(
                "`task_record: not_created` with any other next action")
            self.assertLess(result_handling_flat.index("supervisor_upgrade_required"), generic_stop)
            self.assertLess(result_handling_flat.index("workspace_provision_pending"), generic_stop)
            self.assertLess(result_handling_flat.index("workspace_busy"), generic_stop)
            self.assertLess(result_handling_flat.index("resource_pressure"), generic_stop)
            self.assertIn("same `continue`", result_handling_flat)
            self.assertIn("exact original admission argv once", result_handling_flat)
            self.assertIn("supervisor_control.state: migrated", result_handling_flat)
            self.assertIn("supervisor_control.next_action: retry_dispatch", result_handling_flat)
            self.assertIn("task_record: unknown", result_handling_flat)
            self.assertIn("do not retry an uncertain task creation", result_handling_flat)
            self.assertIn("argv-equivalent `continue`", continuation)
            self.assertIn("continue remains continue", routing_rule)

    def test_skill_migration_guidance_and_eval_preserve_continue_intent(self):
        self.assert_migration_guidance_matches_contract()

        evaluations = json.loads((routing_source.SKILL / "evals/evals.json").read_text(encoding="utf-8"))
        migration_case = next(case for case in evaluations["cases"]
                              if case["name"] == "continue-supervisor-migration")
        self.assertEqual(migration_case["expected"], [
            "run same-root supervisor migrate exactly once",
            "retry the argv-equivalent continue exactly once",
            "one linked successor",
            "zero fresh dispatch commands",
            "zero direct provider calls",
        ])

    def test_suite_is_balanced_with_fixed_holdout(self):
        cases = routing_records.read_json(routing_source.CASES)["cases"]
        self.assertEqual(len({c["name"] for c in cases}), len(cases))
        diagnosis = [case for case in cases if "paired_case_id" in case]
        leaves = routing_pairs.paired_scenarios(cases)
        self.assertEqual(len(diagnosis), 6)
        self.assertEqual(len(routing_records.read_json(routing_source.SKILL / "evals/cases.json")["cases"]), 3)
        self.assertEqual({case["paired_case_id"] for case in diagnosis}, set(leaves))
        self.assertEqual(len({case["fixture_scenario"] for case in diagnosis}), 6)
        self.assertTrue(all(case["external"] is False for case in diagnosis))
        cases = [case for case in cases if "paired_case_id" not in case and "team_scenario" not in case]
        holdouts = [c for c in cases if c.get("holdout")]
        self.assertEqual({c["name"] for c in holdouts}, {
            "recheck-recoverable", "recheck-still-rejected",
            "external-collaboration-holdout"})
        self.assertEqual({c.get("fixture_scenario") for c in holdouts},
                         {None, "recoverable-rejection", "still-rejected-recheck"})
        self.assertTrue(all(c["external"] and c["split"] == "validation" for c in holdouts))
        regressions = [c for c in cases if c.get("regression")]
        self.assertEqual({c["name"] for c in regressions}, {
            "requested-model-effort", "ambiguous-model", "parallel-receipts",
            "subagent-external", "explicit-bypass"})
        self.assertEqual(sum(c["external"] for c in regressions), 4)
        cases = [c for c in cases if not c.get("regression") and not c.get("holdout")]
        ccr_cases = [c for c in cases if c["name"].startswith("ccr-")]
        self.assertEqual(len(ccr_cases), 6)
        self.assertTrue(any(not c["external"] for c in ccr_cases))
        self.assertTrue(any(c.get("model") == "local-review" for c in ccr_cases))
        cases = [c for c in cases if not c["name"].startswith("ccr-")]
        self.assertEqual(len(cases), 20)
        for split, count in (("development", 12), ("validation", 8)):
            rows = [c for c in cases if c["split"] == split]
            self.assertEqual(len(rows), count)
            self.assertEqual(sum(c["external"] for c in rows), count // 2)


if __name__ == "__main__":
    unittest.main()
