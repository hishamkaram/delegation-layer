"""Prompt, hook and launch controls for competing integrations."""

import unittest
import json
import subprocess
from scripts.acceptance.skill_routing import harness as routing_harness
from scripts.acceptance.skill_routing import source as routing_source
import shlex
from scripts.acceptance.skill_routing.tests.contracts.fixture import RoutingCase


class HarnessTests(RoutingCase):
    def test_hook_mode_is_explicit_and_uses_the_candidate_helper(self):
        workspace = self.root / "workspace with ' quote"
        claude = routing_harness.routing_hook_arguments("claude", workspace)
        config = json.loads(claude[1])
        self.assertEqual(set(config["hooks"]), {"SessionStart", "SubagentStart"})
        for event, groups in config["hooks"].items():
            self.assertEqual(shlex.split(groups[0]["hooks"][0]["command"]),
                             ["/bin/sh", str(workspace / ".claude/skills/agent-integration/scripts/delegate-routing-context.sh"), event])
        codex = routing_harness.routing_hook_arguments("codex", workspace)
        self.assertIn("--dangerously-bypass-hook-trust", codex)
        self.assertTrue(any(value.startswith("hooks.SubagentStart=") for value in codex))
        with self.assertRaisesRegex(ValueError, "supported only"):
            routing_harness.routing_hook_arguments("hermes", workspace)
        for event in ("SessionStart", "SubagentStart"):
            result = subprocess.run(["/bin/sh", str(routing_source.SKILL / "scripts/delegate-routing-context.sh"), event],
                                    input="{}", text=True, capture_output=True, timeout=10,
                                    env={"PATH": "/usr/bin:/bin"}, check=True)
            context = json.loads(result.stdout)["hookSpecificOutput"]["additionalContext"]
            self.assertTrue(context.startswith("When a rule below calls for agent-integration and its complete text is missing, "))
            self.assertIn("use the native Skill loader when available", context)
            self.assertIn("read the whole file at " + str(routing_source.SKILL / "SKILL.md") + " in one read, never an excerpt.", context)
            self.assertIn("before deciding whether to keep or assign substantive", context)
            self.assertIn("Agents working from bounded briefs or assignments skip discovery unless explicitly authorized to allocate work.", context)
            self.assertIn("explicit native-only or no-delegation instructions", context)
            self.assertIn("still resolve any explicit Team/Member target", context)
            self.assertIn("retain its saved selection without Team discovery", context)
            self.assertIn("including after compaction", context)
            self.assertIn("Before classifying admission, even provisionally, read and apply "
                          "references/result-handling.md#task-creation", context)
            self.assertEqual("You are a native subagent:" in context, event == "SubagentStart")

    def test_commands_do_not_preload_skill_or_disable_competitors(self):
        for harness in ("codex", "claude", "hermes"):
            argv, stdin = routing_harness.command(harness, None, self.case["prompt"])
            self.assertNotIn("--skills", argv)
            self.assertNotIn("--bare", argv)
            self.assertNotIn("--safe-mode", argv)
            self.assertNotIn("--append-system-prompt", argv)
            self.assertTrue(stdin == self.case["prompt"] or self.case["prompt"] in argv)

    def test_explicit_routing_prompt_teaches_leading_root_without_changing_default_prompt(self):
        state = self.root / "owned ' quoted state"
        case = dict(self.case, root_mode="explicit", prompt="Use @ROOT@ for the task.")
        prompt = routing_harness.routing_prompt(case, state)
        self.assertIn(str(state), prompt)
        self.assertNotIn("@ROOT@", prompt)
        prefix = prompt.split("`", 2)[1]
        self.assertEqual(shlex.split(prefix), ["delegate", "--root", str(state)])
        self.assertIn("before the command", prompt)
        self.assertEqual(routing_harness.routing_prompt(self.case, state), self.case["prompt"])


if __name__ == "__main__":
    unittest.main()
