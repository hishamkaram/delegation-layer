"""The mode-switch control accepts only a chain that changes mode and keeps its conversation."""

from __future__ import annotations

from pathlib import Path
import sys
import tempfile
from types import SimpleNamespace
import unittest

repository_root = str(Path(__file__).resolve().parents[4])
if repository_root not in sys.path:
    sys.path.insert(0, repository_root)

from scripts.acceptance.evidence.validation import AcceptanceFailure
from scripts.acceptance.native import mode_switch
from scripts.acceptance.native.dispatch import dispatch_argv
from scripts.acceptance.native.selection import _scenario


class ModeSwitchTests(unittest.TestCase):
    def test_the_chain_crosses_both_ways_and_inherits_once(self):
        modes = [turn.mode for turn in mode_switch.TURNS]
        self.assertEqual(modes, ["ordinary", "interactive", "interactive", "ordinary"])
        self.assertEqual([mode_switch.flags(turn.name) for turn in mode_switch.TURNS],
                         [["--interactive=false"], ["--interactive"], [], ["--interactive=false"]])

    def test_the_first_dispatch_chooses_ordinary_explicitly(self):
        owner = SimpleNamespace(provider="codex:exec", mode="unrestricted", workspace="/workspace",
                                scenario=mode_switch.SCENARIO, args=SimpleNamespace(),
                                task_command_prefix=lambda: ["delegate"])
        argv = dispatch_argv(owner, "a" * 32, Path("/brief"))
        self.assertEqual([item for item in argv if str(item).startswith("--interactive")], ["--interactive=false"])

    def test_response_and_saved_request_must_both_name_the_mode(self):
        ordinary, interactive = mode_switch.TURNS[0], mode_switch.TURNS[1]
        mode_switch.verify_mode(ordinary, {"interaction_mode": "ordinary"}, {"requested_config": {}})
        mode_switch.verify_mode(interactive, {"interaction_mode": "interactive"},
                                {"requested_config": {"interactive": True}})
        for name, turn, response, record in (
                ("silent response", ordinary, {}, {"requested_config": {}}),
                ("wrong response", interactive, {"interaction_mode": "ordinary"},
                 {"requested_config": {"interactive": True}}),
                ("wrong record", interactive, {"interaction_mode": "interactive"}, {"requested_config": {}}),
                ("no configuration", ordinary, {"interaction_mode": "ordinary"}, {})):
            with self.subTest(name), self.assertRaises(AcceptanceFailure):
                mode_switch.verify_mode(turn, response, record)

    def test_only_permission_modes_with_both_interaction_modes_are_supported(self):
        for provider, permission in (("codex:exec", "read-only"), ("codex:exec", "workspace-write"),
                                     ("codex:exec", "unrestricted"), ("claude:print", "read-only"),
                                     ("claude:print", "workspace-write"), ("ccr:print", "read-only"),
                                     ("ccr:print", "workspace-write"), ("opencode:run", "read-only"),
                                     ("opencode:run", "workspace-write"), ("pi:json", "read-only"),
                                     ("pi:json", "workspace-write")):
            self.assertEqual(_scenario(provider, permission, mode_switch.SCENARIO), "mode-switch")
        for provider, permission in (("claude:print", "unrestricted"), ("codex:review", "read-only"),
                                     ("opencode:run", "unrestricted")):
            with self.subTest(provider=provider), self.assertRaises(AcceptanceFailure):
                _scenario(provider, permission, mode_switch.SCENARIO)

    def test_no_other_scenario_gains_unrestricted_permission(self):
        for scenario in (None, "read-only", "write", "permissions", "interactive", "mcp", "non-git"):
            with self.subTest(scenario=scenario), self.assertRaisesRegex(AcceptanceFailure, "unrestricted"):
                _scenario("codex:exec", "unrestricted", scenario)

    def test_only_the_first_brief_contains_the_word(self):
        with tempfile.TemporaryDirectory(prefix="mode-switch-") as directory:
            owner = SimpleNamespace(briefs=Path(directory))
            texts = [mode_switch.write_brief(owner, turn, "SECRET").read_text() for turn in mode_switch.TURNS]
        self.assertIn("SECRET", texts[0])
        for text in texts[1:]:
            self.assertNotIn("SECRET", text)


if __name__ == "__main__":
    unittest.main()
