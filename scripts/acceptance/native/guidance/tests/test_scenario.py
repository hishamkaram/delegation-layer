"""Each guidance scenario runs only where its native protocol is checked."""

from __future__ import annotations

from pathlib import Path
import sys
from types import SimpleNamespace
import unittest
from unittest import mock

repository_root = str(Path(__file__).resolve().parents[5])
if repository_root not in sys.path:
    sys.path.insert(0, repository_root)

from scripts.acceptance.evidence.validation import AcceptanceFailure
from scripts.acceptance.native.constants import GUIDANCE_AGENT_SCENARIO, GUIDANCE_SCENARIO, GUIDANCE_SCENARIOS
from scripts.acceptance.native.dispatch import dispatch_argv
from scripts.acceptance.native.guidance import claude, codex, moments, pi, scenario as guidance
from scripts.acceptance.native.selection import _scenario


class ScenarioTests(unittest.TestCase):
    def test_a_provider_is_supported_only_in_its_permission_mode(self):
        for scenario in GUIDANCE_SCENARIOS:
            for provider in ("claude:print", "ccr:print"):
                self.assertEqual(_scenario(provider, "workspace-write", scenario), scenario)
        for provider, permission in (("codex:exec", "read-only"), ("pi:json", "workspace-write")):
            self.assertEqual(_scenario(provider, permission, GUIDANCE_SCENARIO), GUIDANCE_SCENARIO)
        for scenario, provider, permission in (
                (GUIDANCE_SCENARIO, "claude:print", "read-only"),
                (GUIDANCE_SCENARIO, "ccr:print", "read-only"),
                (GUIDANCE_SCENARIO, "codex:exec", "workspace-write"),
                (GUIDANCE_SCENARIO, "codex:review", "read-only"),
                (GUIDANCE_SCENARIO, "pi:json", "read-only"),
                (GUIDANCE_AGENT_SCENARIO, "pi:json", "workspace-write"),
                (GUIDANCE_AGENT_SCENARIO, "claude:print", "read-only"),
                (GUIDANCE_AGENT_SCENARIO, "codex:exec", "read-only")):
            with self.subTest(scenario=scenario, provider=provider, permission=permission), \
                    self.assertRaisesRegex(AcceptanceFailure, f"^{scenario} scenario requires .*claude:print with workspace-write"):
                _scenario(provider, permission, scenario)

    def test_the_provider_selects_the_control_for_its_protocol(self):
        with mock.patch.object(moments, "run", return_value=1) as guided, mock.patch.object(claude, "run", return_value=2):
            for provider, control in (("codex:exec", codex.CONTROL), ("pi:json", pi.CONTROL)):
                owner = SimpleNamespace(provider=provider)
                with self.subTest(provider=provider):
                    self.assertEqual(guidance.run(owner), 1)
                    guided.assert_called_with(owner, control)
            for provider in ("claude:print", "ccr:print"):
                with self.subTest(provider=provider):
                    self.assertEqual(guidance.run(SimpleNamespace(provider=provider)), 2)

    def test_the_task_is_dispatched_as_interactive(self):
        for scenario, provider, permission in (
                (GUIDANCE_SCENARIO, "ccr:print", "workspace-write"), (GUIDANCE_AGENT_SCENARIO, "ccr:print", "workspace-write"),
                (GUIDANCE_SCENARIO, "codex:exec", "read-only"), (GUIDANCE_SCENARIO, "pi:json", "workspace-write")):
            owner = SimpleNamespace(provider=provider, mode=permission, workspace="/workspace",
                                    scenario=scenario, args=SimpleNamespace(model="alias"),
                                    task_command_prefix=lambda: ["delegate"])
            self.assertIn("--interactive", dispatch_argv(owner, "a" * 32, Path("/brief")))


if __name__ == "__main__":
    unittest.main()
