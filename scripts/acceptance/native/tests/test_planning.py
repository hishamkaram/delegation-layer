"""A planning gate checks explicit retained state, without claiming model quality."""

import json
from pathlib import Path
import tempfile
from types import SimpleNamespace
import unittest

from scripts.acceptance.evidence.validation import AcceptanceFailure
from scripts.acceptance.native.operations import brief
from scripts.acceptance.native.planning import REQUIREMENTS, verify_plan
from scripts.acceptance.native.selection import _scenario


class PlanningCheckpointTests(unittest.TestCase):
    def value(self):
        return {"checkpoint": "known-checkpoint", "requirements": list(REQUIREMENTS),
                "plan": ["Read the marker file using a native tool.", "Report its exact contents."]}

    def test_exact_checkpoint_requirements_and_prior_plan_are_retained(self):
        data = json.dumps(self.value()).encode()
        verify_plan(data, "known-checkpoint")
        verify_plan(data, "known-checkpoint", original=data)
        changed = self.value()
        changed["plan"] = ["Another plan", "Another step"]
        with self.assertRaisesRegex(AcceptanceFailure, "prior plan"):
            verify_plan(json.dumps(changed).encode(), "known-checkpoint", original=data)

    def test_missing_checkpoint_requirements_or_unstructured_text_fails(self):
        for payload in (b"I remember it", b"{}", b'{"checkpoint":"wrong"}',
                        json.dumps(dict(self.value(), requirements=[])).encode(),
                        json.dumps(dict(self.value(), plan=["one"])).encode()):
            with self.subTest(payload=payload), self.assertRaises(AcceptanceFailure):
                verify_plan(payload, "known-checkpoint")

    def test_bounded_additive_notice_is_opaque_and_complete_object_is_retained(self):
        value = dict(self.value(), notice="Native memory service is unavailable.")
        data = json.dumps(value).encode()
        verify_plan(data, "known-checkpoint")
        verify_plan(data, "known-checkpoint", original=data)
        changed = dict(value, notice="A changed notice is still a changed original object.")
        with self.assertRaisesRegex(AcceptanceFailure, "prior plan"):
            verify_plan(json.dumps(changed).encode(), "known-checkpoint", original=data)

    def test_retention_preserves_json_types_including_nested_boolean_numbers(self):
        def payload(notice: str) -> bytes:
            return (json.dumps(self.value())[:-1] + ', "notice":' + notice + '}').encode()

        for before, after in (("true", "1"), ("false", "0.0"),
                               ('{"nested":[true]}', '{"nested":[1.0]}'),
                               ("9007199254740992.1", "9007199254740992.2")):
            with self.subTest(before=before, after=after), self.assertRaisesRegex(AcceptanceFailure, "prior plan"):
                verify_plan(payload(after), "known-checkpoint", original=payload(before))
        for before, after in (("1", "1.00"), ("1e3", "1000"), ("-0", "0.0")):
            with self.subTest(before=before, after=after):
                verify_plan(payload(after), "known-checkpoint", original=payload(before))
        before = json.dumps(dict(self.value(), notice={"a": [True, 1], "b": None})).encode()
        after = json.dumps(dict(self.value(), notice={"b": None, "a": [True, 1]}),
                           sort_keys=True, indent=2).encode()
        verify_plan(after, "known-checkpoint", original=before)

    def test_deep_opaque_values_retain_full_json_equality_without_comparison_recursion(self):
        def payload(leaf: str) -> bytes:
            nested = "[" * 700 + leaf + "]" * 700
            result = (json.dumps(self.value())[:-1] + ', "notice":' + nested + '}').encode()
            self.assertLessEqual(len(result), 8192)
            return result

        unchanged = payload("0")
        verify_plan(unchanged, "known-checkpoint", original=unchanged)
        for before, after in (("0", "1"), ("true", "1")):
            with self.subTest(before=before, after=after), self.assertRaisesRegex(AcceptanceFailure, "prior plan"):
                verify_plan(payload(after), "known-checkpoint", original=payload(before))

    def test_additive_fields_never_override_required_values_or_relax_json_bounds(self):
        for field, value, message in (("checkpoint", "wrong", "checkpoint"),
                                      ("requirements", [], "requirements"),
                                      ("plan", ["only one"], "two to five")):
            payload: dict[str, object] = self.value()
            payload["notice"] = "known-checkpoint; valid requirements and plan"
            payload[field] = value
            with self.subTest(field=field), self.assertRaisesRegex(AcceptanceFailure, message):
                verify_plan(json.dumps(payload).encode(), "known-checkpoint")
        with self.assertRaisesRegex(AcceptanceFailure, "bounded JSON limit"):
            verify_plan(json.dumps(dict(self.value(), notice="x" * 8192)).encode(), "known-checkpoint")
        duplicate = json.dumps(self.value())[:-1] + ', "checkpoint": "known-checkpoint"}'
        with self.assertRaisesRegex(AcceptanceFailure, "one bounded JSON object"):
            verify_plan(duplicate.encode(), "known-checkpoint")
        with self.assertRaisesRegex(AcceptanceFailure, "JSON object"):
            verify_plan(b'[]', "known-checkpoint")
        with self.assertRaisesRegex(AcceptanceFailure, "missing required"):
            verify_plan(b'{"notice":"checkpoint and requirements retained"}', "known-checkpoint")
        for constant in (float("nan"), float("inf"), -float("inf")):
            with self.subTest(constant=constant), self.assertRaisesRegex(AcceptanceFailure, "JSON object"):
                verify_plan(json.dumps(dict(self.value(), notice=constant)).encode(), "known-checkpoint")

    def test_resume_brief_does_not_repeat_the_checkpoint_or_original_plan(self):
        with tempfile.TemporaryDirectory(prefix="native-planning-brief-") as temporary:
            root = Path(temporary)
            owner = SimpleNamespace(provider="codex:exec", scenario="planning", mode="read-only",
                workspace_marker=root / "marker.txt", briefs=root, planning_checkpoint="secret-checkpoint")
            first = brief(owner, "fresh").read_text()
            resumed = brief(owner, "resume", continuation=True).read_text()
            self.assertIn("secret-checkpoint", first)
            self.assertNotIn("secret-checkpoint", resumed)
            self.assertNotIn("inspect-marker", resumed)
            self.assertIn("exact previous", resumed)

    def test_planning_is_only_a_supported_read_only_case(self):
        for provider in ("claude:print", "codex:exec"):
            self.assertEqual(_scenario(provider, "read-only", "planning"), "planning")
        for provider, mode in (("pi:json", "read-only"), ("codex:exec", "workspace-write")):
            with self.assertRaises(AcceptanceFailure):
                _scenario(provider, mode, "planning")
