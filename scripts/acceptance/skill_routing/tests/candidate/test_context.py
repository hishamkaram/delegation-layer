"""Prepared skill selection and native controls."""

import json
from types import SimpleNamespace
from unittest.mock import patch

from scripts.acceptance.skill_routing import candidate_context as candidate
from scripts.acceptance.skill_routing.tests.candidate.fixture import CandidateCase


class PreparedContextTests(CandidateCase):
    def test_metadata_aliases_resolve_and_invalid_or_ambiguous_paths_fail(self):
        self.assertEqual(candidate.skill_paths(self.context(["r0/agent-integration/SKILL.md"])), [self.skill])
        for document in (self.context(["unknown/agent-integration/SKILL.md"]), {}, [1],
                         [{"content": "not a block list"}]):
            with self.subTest(document=document), self.assertRaises(ValueError):
                candidate.skill_paths(document)

    def test_codex_discovers_plugin_competitor_then_validates_final_same_workspace_context(self):
        competitor = self.root / "installed-plugin/agent-integration/SKILL.md"
        captures = []
        def capture(name, argv):
            captures.append((name, argv))
            path = self.root / (name + ".json")
            paths = [str(self.skill), str(competitor)] if name == "prepared-discovery-context" else [str(self.skill)]
            path.write_text(json.dumps(self.context(paths)))
            return path
        hooks = ("-c", 'hooks.SessionStart=[{hooks=[{type="command",command="/candidate/hook"}]}]')
        with patch.object(candidate.Path, "home", return_value=self.root):
            prepared = candidate.prepare(SimpleNamespace(capture=capture), "/codex", "codex", self.workspace,
                                         self.source, self.root / "delegate", model="exact-model", routing_arguments=hooks)
        self.assertIn(str(competitor), next(argument for argument in prepared.arguments if argument.startswith("skills.config=")))
        self.assertEqual(prepared.skill, self.skill)
        for _name, argv in captures:
            self.assertEqual(argv[1:3], list(hooks))
            self.assertEqual(argv[-2:], ["debug", "prompt-input"])
            self.assertIn('model="exact-model"', argv)
            for control in ("allow_login_shell=false", "features.shell_snapshot=false", "features.shell_snapshot_v2=false"):
                self.assertIn(control, argv)
                self.assertIn(control, prepared.arguments)
            for forbidden in ("--ignore-user-config", "--ignore-rules", "--disable", "mcp_servers={}"):
                self.assertNotIn(forbidden, argv)
        self.assertFalse(any(argument.startswith("skills.config=") for argument in captures[0][1]))
        self.assertEqual(prepared.evidence["shell_controls"], [
            "allow_login_shell=false", "features.shell_snapshot=false", "features.shell_snapshot_v2=false",
        ])

    def test_prepared_visible_skills_preserve_unrelated_baseline_entries(self):
        unrelated = self.root / "unrelated/SKILL.md"
        def context(include_unrelated):
            document = self.context([str(self.skill)])
            if include_unrelated:
                document[0]["content"][0]["text"] += (
                    "\n- other-skill: Keep normal skills; may mention agent-integration (file: " + str(unrelated) + ")")
            return document
        for before, after in ((True, False), (False, True), (True, True)):
            calls = []
            def capture(name, argv):
                calls.append(argv)
                path = self.root / (name + ".json")
                path.write_text(json.dumps(context(before if name == "prepared-discovery-context" else after)))
                return path
            with self.subTest(before=before, after=after), patch.object(candidate.Path, "home", return_value=self.root):
                if before != after:
                    with self.assertRaisesRegex(ValueError, "unrelated visible skills.*dedicated native context"):
                        candidate.prepare(SimpleNamespace(capture=capture), "/codex", "codex", self.workspace,
                                          self.source, self.root / "delegate")
                else:
                    prepared = candidate.prepare(SimpleNamespace(capture=capture), "/codex", "codex", self.workspace,
                                                 self.source, self.root / "delegate")
                    self.assertEqual(prepared.evidence["visible_skill_comparison"], "baseline-with-target-replaced")
                self.assertEqual(len(calls), 2)
                self.assertFalse(any(argument.startswith("skills.config=") for argument in calls[0]))

    def test_conflicting_plugin_with_other_skills_requires_a_dedicated_context(self):
        profile = self.root / "codex"
        plugin = profile / "plugins/cache/delegation-market/delegation-layer/0.7.0"
        def capture(name, _argv):
            document = self.context([str(self.skill)])
            if name == "prepared-discovery-context":
                document[0]["content"][0]["text"] += (
                    "\n- delegation-layer:agent-integration: Old skill (file: "
                    + str(plugin / "skills/agent-integration/SKILL.md") + ")"
                    + "\n- delegation-layer:delegate-upgrade: Preserve upgrade guidance (file: "
                    + str(plugin / "skills/delegate-upgrade/SKILL.md") + ")")
            path = self.root / (name + ".json")
            path.write_text(json.dumps(document))
            return path
        with patch.dict(candidate.os.environ, {"CODEX_HOME": str(profile)}), \
                self.assertRaisesRegex(candidate.PreparedSkillConfigurationChanged, "selected native plugin cache"):
            candidate.prepare(SimpleNamespace(capture=capture), "/codex", "codex", self.workspace,
                              self.source, self.root / "delegate")

    def test_discovered_selected_cache_plugin_blocks_without_plugin_overrides(self):
        profile = self.root / "codex-profile with space"
        competitor = profile / "plugins/cache/delegation-market/delegation-layer/0.7.0/skills/agent-integration/SKILL.md"
        calls = []
        def capture(name, argv):
            calls.append(argv)
            paths = [str(self.skill), str(competitor)] if name == "prepared-discovery-context" else [str(self.skill)]
            path = self.root / (name + ".json")
            path.write_text(json.dumps(self.context(paths)))
            return path
        with patch.dict(candidate.os.environ, {"CODEX_HOME": str(profile)}):
            with self.assertRaisesRegex(candidate.PreparedSkillConfigurationChanged, "dedicated native context"):
                candidate.prepare(SimpleNamespace(capture=capture), "/codex", "codex", self.workspace,
                                  self.source, self.root / "delegate")
        self.assertEqual(len(calls), 1)
        self.assertFalse(any(argument.startswith(("plugins.", "skills.config=")) for argument in calls[0]))
        self.assertEqual([argument for argument in calls[0] if argument.startswith("features.")], [
            "features.shell_snapshot=false", "features.shell_snapshot_v2=false",
        ])

    def test_selected_cache_and_malformed_native_metadata_boundaries_remain_explicit(self):
        profile = self.root / "codex"
        cache = profile / "plugins/cache"
        with patch.dict(candidate.os.environ, {"CODEX_HOME": str(profile)}):
            self.assertTrue(candidate._selected_plugin_skill(
                cache / "marketplace/delegation-layer/0.7.0/skills/agent-integration/SKILL.md"))
            self.assertFalse(candidate._selected_plugin_skill(
                self.root / "unrelated/marketplace/delegation-layer/0.7.0/skills/agent-integration/SKILL.md"))
            for path in ("relative/agent-integration/SKILL.md", str(cache / "../other/agent-integration/SKILL.md"),
                         str(cache / "agent-integration/not-a-skill.txt")):
                with self.subTest(path=path), self.assertRaises(ValueError):
                    candidate.skill_paths(self.context([path]))
        ambiguous = self.context([str(self.skill)])
        ambiguous[0]["content"][0]["text"] += '\n- `r0` = `/different/root`'
        with self.assertRaisesRegex(ValueError, "ambiguous native skill root alias"):
            candidate.skill_paths(ambiguous)

    def test_clean_profile_personal_symlink_to_other_profile_cache_is_not_an_active_plugin(self):
        physical = self.root / "physical-parent"
        physical.mkdir()
        logical = self.root / "logical-parent"
        logical.symlink_to(physical, target_is_directory=True)
        profile = logical / "clean-profile"
        external = logical / "other-profile/plugins/cache/market/plugin/0.7.0/skills/agent-integration/SKILL.md"
        external.parent.mkdir(parents=True)
        external.write_text("old personal skill target")
        personal = profile / "skills/agent-integration/SKILL.md"
        personal.parent.mkdir(parents=True)
        personal.symlink_to(external)
        def capture(name, _argv):
            paths = [str(self.skill), str(personal)] if name == "prepared-discovery-context" else [str(self.skill)]
            path = self.root / (name + ".json")
            path.write_text(json.dumps(self.context(paths)))
            return path
        with patch.dict(candidate.os.environ, {"CODEX_HOME": str(profile)}):
            self.assertFalse(candidate._selected_plugin_skill(personal))
            self.assertFalse(candidate._selected_plugin_skill(personal.resolve()))
            prepared = candidate.prepare(SimpleNamespace(capture=capture), "/codex", "codex", self.workspace,
                                         self.source, self.root / "delegate")
        disabled = prepared.evidence["disabled_skills"]
        if not isinstance(disabled, list):
            raise AssertionError("prepared context did not record its disabled skill paths")
        self.assertIn(str(personal), disabled)
        self.assertNotEqual(str(external), str(external.resolve()))
        self.assertIn(str(external.resolve(strict=True)), disabled)
        self.assertFalse(any(argument.startswith("plugins.") for argument in prepared.arguments))
        self.assertEqual([argument for argument in prepared.arguments if argument.startswith("features.")], [
            "features.shell_snapshot=false", "features.shell_snapshot_v2=false",
        ])

    def test_duplicate_or_wrong_final_candidate_blocks_before_execution(self):
        for paths in ([str(self.skill), str(self.skill)], [str(self.root / "other/agent-integration/SKILL.md")]):
            def capture(name, _argv):
                path = self.root / (name + ".json")
                path.write_text(json.dumps(self.context(paths)))
                return path
            with self.subTest(paths=paths), patch.object(candidate.Path, "home", return_value=self.root), \
                    self.assertRaisesRegex(ValueError, "uniquely"):
                candidate.prepare(SimpleNamespace(capture=capture), "/codex", "codex", self.workspace,
                                  self.source, self.root / "delegate")

    def test_claude_preparation_uses_plugin_settings_without_duplicate_hook_injection(self):
        skill = self.source / "plugins/delegation-layer/skills/agent-integration/SKILL.md"
        skill.parent.mkdir(parents=True)
        skill.write_text(self.text)
        run = self.root / "run"
        (run / "candidate-bin").mkdir(parents=True)
        binaries = self.root / "bin"
        binaries.mkdir()
        for name in ("delegate", "delegate-run", "pueue", "pueued"):
            path = binaries / name
            path.write_text("#!/bin/sh\nexit 0\n")
            path.chmod(0o700)
        calls = []
        def capture(name, argv):
            calls.append(argv)
            path = self.root / (name + ".txt")
            path.write_text("--plugin-dir --settings --include-hook-events" if name == "prepared-native-help" else "")
            return path
        owner = SimpleNamespace(capture=capture, run=run, client=binaries / "pueue", daemon_path=binaries / "pueued",
                                processes=SimpleNamespace(environment={}))
        prepared = candidate.prepare(owner, "/claude", "claude", self.workspace, self.source, binaries / "delegate")
        self.assertEqual(json.loads(prepared.arguments[3]), {"skillOverrides": {"agent-integration": "off"}})
        self.assertIn("--include-hook-events", prepared.arguments)
        self.assertNotIn("--safe-mode", prepared.arguments)
        self.assertNotIn("--bare", prepared.arguments)
        self.assertNotIn("hooks", prepared.arguments[3])
        self.assertEqual(owner.processes.environment, {"DELEGATION_LAYER_INSTALL_DIR": str(run / "candidate-bin")})
        self.assertTrue((run / "candidate-bin/delegate-run").samefile(binaries / "delegate-run"))
        self.assertIn("CLAUDE_PLUGIN_ROOT=" + str(self.source / "plugins/delegation-layer"), calls[-1])
