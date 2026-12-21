"""Correlate native events with the full candidate read."""

import hashlib
import json
import shlex

from scripts.acceptance.skill_routing import transcript as run_evidence
from scripts.acceptance.skill_routing.tests.candidate.fixture import CandidateCase


class TranscriptTests(CandidateCase):
    def write_events(self, events):
        self.transcript.write_text("".join(json.dumps(event) + "\n" for event in events))

    def codex_event(self, **changes):
        return {"type": "item.completed", "item": {"type": "command_execution", "status": "completed", "exit_code": 0,
                                                   "command": "cat " + str(self.skill), "aggregated_output": self.text,
                                                   **changes}}

    def verify(self, *, require_read=True):
        return run_evidence.verify_run("codex", self.controls, self.transcript, source_skill=self.source_skill,
                                    require_read=require_read)

    def test_codex_requires_full_successful_structured_read_not_path_echo_or_model_prose(self):
        self.write_events([self.codex_event()])
        evidence = self.verify()
        self.assertTrue(evidence["candidate_read"])
        self.assertFalse(evidence["native_hook_observed"])
        cases = [self.codex_event(exit_code=1), self.codex_event(aggregated_output=str(self.skill)),
                 self.codex_event(command="printf " + str(self.skill)),
                 {"type": "item.completed", "item": {"type": "agent_message", "text": self.text + str(self.skill)}}]
        for event in cases:
            with self.subTest(event=event):
                self.write_events([event])
                with self.assertRaisesRegex(ValueError, "successful candidate skill read"):
                    self.verify()

    def test_codex_accepts_completed_literal_reads_inside_observed_shell_compounds(self):
        path = shlex.quote(str(self.skill))
        for command in (
            "find .claude -name SKILL.md; for f in .claude/*; do cat \"$f\"; done; echo; cat " + path,
            shlex.join(["/bin/zsh", "-lc", "pwd; rg routing .; cat /engineering/SKILL.md /tests/SKILL.md "
                        + path + " /old/SKILL.md"]),
            shlex.join(["/bin/bash", "-lc", "pwd && sed -n '1,240p' " + path]),
            "pwd\ncat -- " + path,
        ):
            with self.subTest(command=command):
                self.write_events([self.codex_event(command=command)])
                self.assertTrue(self.verify()["candidate_read"])
        for command in ("echo " + path, "printf '%s' " + path, "cat /wrong/SKILL.md", "cat SKILL.md"):
            with self.subTest(command=command):
                self.write_events([self.codex_event(command=command)])
                with self.assertRaisesRegex(ValueError, "successful candidate skill read"):
                    self.verify()

    def test_claude_bash_read_requires_correlated_successful_complete_literal_output(self):
        command = "find .claude -name SKILL.md; echo; cat " + shlex.quote(str(self.skill))
        def events(*, output=self.text, error=False, result_id="bash-1", read_command=command):
            return self.claude_events()[:2] + [
                {"type": "assistant", "message": {"content": [{"type": "tool_use", "name": "Bash", "id": "bash-1",
                                                                 "input": {"command": read_command}}]}},
                {"type": "user", "message": {"content": [{"type": "tool_result", "tool_use_id": result_id,
                                                            "content": output, "is_error": error}]}},
            ]
        def verify(value):
            self.write_events(value)
            return run_evidence.verify_run("claude", self.controls, self.transcript,
                                        source_skill=self.source_skill, require_read=True)
        self.assertTrue(verify(events())["candidate_read"])
        self.assertTrue(verify(events(output=[{"type": "text", "text": self.text}]))["candidate_read"])
        for value in (events(output=str(self.skill)), events(output=self.text[:10]), events(error=True),
                      events(result_id="unmatched"), events(read_command="echo " + str(self.skill)),
                      events(read_command="printf '%s' " + str(self.skill)), events(read_command="cat /wrong/SKILL.md"),
                      events(read_command="cat .agents/skills/agent-integration/SKILL.md")):
            with self.subTest(value=value), self.assertRaisesRegex(ValueError, "successful candidate skill read"):
                verify(value)

    def test_codex_exact_workspace_relative_spelling_keeps_full_source_and_native_success_requirements(self):
        relative = ".agents/skills/agent-integration/SKILL.md"
        command = shlex.join(["/bin/zsh", "-lc", "cat " + relative])
        self.write_events([self.codex_event(command=command)])
        self.assertTrue(self.verify()["candidate_read"])
        for changed in (
            {"command": "cat ./" + relative}, {"command": "cat ../" + relative},
            {"command": 'cat "$candidate"'}, {"command": "cat " + relative + "/../SKILL.md"},
            {"command": "cd /other; cat " + relative}, {"command": "pushd /other; cat " + relative},
            {"command": "popd; cat " + relative}, {"aggregated_output": relative},
            {"aggregated_output": self.text[:10]}, {"exit_code": 1},
        ):
            with self.subTest(changed=changed):
                self.write_events([self.codex_event(command=command, **changed)] if "command" not in changed
                                  else [self.codex_event(**changed)])
                with self.assertRaisesRegex(ValueError, "successful candidate skill read"):
                    self.verify()
        self.write_events([self.codex_event(command=command)])
        elsewhere = {**self.controls, "candidate_skill": str(self.root / "elsewhere" / relative)}
        with self.assertRaisesRegex(ValueError, "successful candidate skill read"):
            run_evidence.verify_run("codex", elsewhere, self.transcript, source_skill=self.source_skill, require_read=True)

    def test_codex_relative_read_anchors_parent_aliases_without_accepting_other_workspaces(self):
        physical = self.root / "physical-parent"
        physical.mkdir()
        logical = self.root / "logical-parent"
        logical.symlink_to(physical, target_is_directory=True)
        relative = ".agents/skills/agent-integration/SKILL.md"
        skill = logical / "workspace" / relative
        skill.parent.mkdir(parents=True)
        skill.write_text(self.text)
        controls = {**self.controls, "candidate_skill": str(skill)}
        transcript = logical / "stdout.txt"
        events = [self.codex_event(command="cat " + relative)]
        transcript.write_text(json.dumps(events[0]) + "\n")
        self.assertNotEqual(skill, skill.resolve())
        self.assertTrue(run_evidence.verify_run("codex", controls, transcript, source_skill=self.source_skill,
                                             require_read=True)["candidate_read"])
        for candidate_skill, workspace in ((skill, physical / "workspace"), (skill.resolve(), logical / "workspace")):
            with self.subTest(candidate_skill=candidate_skill, workspace=workspace):
                self.assertTrue(run_evidence._codex_read(events, candidate_skill, self.text, workspace))
        for changed in ({"command": "cat ./" + relative}, {"command": "cat ../" + relative},
                        {"command": 'cat "$candidate"'}, {"command": "cd /other; cat " + relative},
                        {"aggregated_output": self.text[:10]}, {"exit_code": 1}):
            with self.subTest(changed=changed):
                event = self.codex_event(**{"command": "cat " + relative, **changed})
                transcript.write_text(json.dumps(event) + "\n")
                with self.assertRaisesRegex(ValueError, "successful candidate skill read"):
                    run_evidence.verify_run("codex", controls, transcript, source_skill=self.source_skill, require_read=True)
        elsewhere = self.root / "distinct-workspace" / relative
        elsewhere.parent.mkdir(parents=True)
        elsewhere.write_text(self.text)
        transcript.write_text(json.dumps(events[0]) + "\n")
        with self.assertRaisesRegex(ValueError, "successful candidate skill read"):
            run_evidence.verify_run("codex", {**controls, "candidate_skill": str(elsewhere)}, transcript,
                                 source_skill=self.source_skill, require_read=True)

    def test_negative_case_may_avoid_read_but_still_requires_current_candidate_identity(self):
        self.write_events([])
        self.assertFalse(self.verify(require_read=False)["candidate_read"])
        self.source_skill.write_text("changed current source")
        with self.assertRaisesRegex(ValueError, "current source"):
            self.verify(require_read=False)

    def claude_events(self, *, read_input=None, content="candidate source contents", error=False):
        plugin = self.skill.parents[2]
        return [
            {"type": "system", "subtype": "init", "plugins": [{"name": "delegation-layer", "path": str(plugin)}]},
            {"type": "system", "subtype": "hook_response", "hook_event": "SessionStart", "exit_code": 0,
             "stdout": "Read the complete agent-integration skill at " + str(self.skill)},
            {"type": "assistant", "message": {"content": [{"type": "tool_use", "name": "Read", "id": "read-1",
                                                             "input": {"file_path": str(self.skill), **(read_input or {})}}]}},
            {"type": "user", "message": {"content": [{"type": "tool_result", "tool_use_id": "read-1",
                                                        "content": content, "is_error": error}]}},
        ]

    def test_claude_requires_hook_plugin_identity_and_successful_whole_file_read(self):
        self.write_events(self.claude_events())
        verify = lambda: run_evidence.verify_run("claude", self.controls, self.transcript,
                                              source_skill=self.source_skill, require_read=True)
        self.assertTrue(verify()["native_hook_observed"])
        for events in (self.claude_events(read_input={"limit": 1}), self.claude_events(read_input={"offset": 2}),
                       self.claude_events(content=""), self.claude_events(error=True), self.claude_events()[2:]):
            with self.subTest(events=events):
                self.write_events(events)
                with self.assertRaises(ValueError):
                    verify()

    def test_claude_native_skill_load_requires_correlated_success_exact_path_and_complete_body(self):
        source = "---\nname: agent-integration\n---\n\n" + self.text
        self.source_skill.write_text(source)
        self.controls["skill_sha256"] = hashlib.sha256(source.encode()).hexdigest()
        events = self.claude_events()[:2] + [
            {"type": "assistant", "message": {"content": [{"type": "tool_use", "name": "Skill", "id": "skill-1",
                                                             "input": {"skill": "delegation-layer:agent-integration"}}]}},
            {"type": "user", "message": {"content": [{"type": "tool_result", "tool_use_id": "skill-1",
                                                        "content": "Launching skill: delegation-layer:agent-integration"}]}},
            {"type": "user", "message": {"content": [{"type": "text", "text":
                "Base directory for this skill: " + str(self.skill.parent) + "\n\n" + self.text}]}},
        ]
        def verify(value):
            self.write_events(value)
            return run_evidence.verify_run("claude", self.controls, self.transcript,
                                        source_skill=self.source_skill, require_read=True)
        self.assertTrue(verify(events)["candidate_read"])
        for index, field, changed in (
            (2, "input", {"skill": "other-plugin:agent-integration"}),
            (3, "is_error", True), (3, "tool_use_id", "unmatched"),
            (3, "content", "Launching skill: agent-integration"),
            (4, "text", "Base directory for this skill: /old/agent-integration\n\n" + self.text),
            (4, "text", "Base directory for this skill: " + str(self.skill.parent) + "\n\n# Candidate skill\n"),
        ):
            with self.subTest(field=field, changed=changed):
                value = json.loads(json.dumps(events))
                value[index]["message"]["content"][0][field] = changed
                with self.assertRaisesRegex(ValueError, "successful candidate skill read"):
                    verify(value)
        with self.assertRaisesRegex(ValueError, "successful candidate skill read"):
            verify([*events[:4], {"type": "assistant", "message": events[4]["message"]}])
