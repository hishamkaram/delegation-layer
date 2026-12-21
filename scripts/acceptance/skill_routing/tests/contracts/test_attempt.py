"""Attempt setup, failure receipts and invocation-local isolation."""

import unittest
from pathlib import Path
import tempfile
from unittest.mock import patch
from scripts.acceptance.directories.operations import DirectoryOwner
from scripts.acceptance.skill_routing import attempt as routing_attempt
from scripts.acceptance.skill_routing import installations as routing_installations
from scripts.acceptance.skill_routing import records as routing_records
from scripts.acceptance.skill_routing import source as routing_source
from scripts.acceptance.skill_routing import summary as routing_summary
from scripts.acceptance.skill_routing import supervisor as routing_supervisor
import os
import shutil
from scripts.acceptance.skill_routing.tests.contracts.fixture import RoutingCase


class AttemptTests(RoutingCase):
    def test_failed_workspace_preparation_rolls_back_owned_directories(self):
        with patch.object(routing_attempt, "prepare_workspace", side_effect=RuntimeError("fixture setup failed")):
            with self.assertRaisesRegex(RuntimeError, "fixture setup failed"):
                routing_attempt.run_case(output=self.root, harness="codex", model=None, case=self.case, repetition=1,
                              delegate_bin=self.candidate)
        self.assertFalse((self.root / "review-1" / "workspace").exists())

    def test_fresh_workspace_contains_candidate_and_no_routing_instructions(self):
        workspace = self.root / "workspace"
        owner = DirectoryOwner()
        owner.create("test workspace", workspace, self.root)
        routing_installations.prepare_workspace(workspace, "claude")
        self.assertEqual((workspace / ".claude/skills/agent-integration/SKILL.md").read_bytes(),
                         (routing_source.SKILL / "SKILL.md").read_bytes())
        self.assertFalse((workspace / "CLAUDE.md").exists())
        self.assertFalse((workspace / "AGENTS.md").exists())
        self.assertFalse((workspace / ".claude/settings.json").exists())
        self.assertFalse((workspace / ".claude/skills/agent-integration/evals").exists())
        self.assertIn("evals/routing.json", routing_installations.candidate_digests())
        owner.rollback()

    def test_missing_executable_produces_blocked_receipt(self):
        with patch.object(shutil, "which", return_value=None):
            routing_attempt.run_case(output=self.root, harness="codex", model=None, case=self.case, repetition=1,
                          delegate_bin=self.candidate)
        receipt = routing_records.read_json(self.root / "review-1/receipt.json")
        self.assertEqual(receipt["status"], "blocked")
        self.assertEqual(receipt["reason"], "required_executable_missing")
        self.assertFalse(Path(receipt["state_root"]).exists())
        self.assertFalse((self.root / "review-1/workspace").exists())
        cleanup = routing_records.read_json(self.root / "review-1/cleanup.json")
        self.assertEqual(cleanup["status"], "removed")

    def test_missing_supervisor_does_not_create_a_private_queue_directory(self):
        with patch.object(shutil, "which", return_value=None), \
                patch.object(tempfile, "mkdtemp") as make_directory:
            with self.assertRaisesRegex(FileNotFoundError, "private test supervisor unavailable"):
                routing_supervisor.AttemptSupervisor(self.root / "run", {}, DirectoryOwner())
        make_directory.assert_not_called()

    def test_closed_attempt_removes_private_supervisor_and_disposable_workspace(self):
        queue_parent = self.root / "queues"
        queue = queue_parent / "skill-queue-run"
        queue.mkdir(parents=True)
        with patch.object(routing_attempt, "AttemptSupervisor") as supervisor, \
                patch.object(shutil, "which", return_value="/mock/bin/tool"):
            owner = supervisor.return_value
            owner.base = queue
            owner.config = self.root / "queue.yml"
            owner.processes.environment = {}
            owner.capture.side_effect = ValueError("stop after setup")
            routing_attempt.run_case(output=self.root, harness="codex", model=None, case=self.case, repetition=1,
                          delegate_bin=self.candidate)

        receipt = routing_records.read_json(self.root / "review-1/receipt.json")
        self.assertEqual(receipt["status"], "blocked")
        self.assertFalse(Path(receipt["state_root"]).exists())
        self.assertFalse((self.root / "review-1/workspace").exists())
        self.assertTrue(queue.exists())
        cleanup = routing_records.read_json(self.root / "review-1/cleanup.json")
        self.assertEqual(cleanup["status"], "removed")

    def test_personal_claude_skill_cannot_masquerade_as_candidate(self):
        profile = self.root / "claude-profile"
        personal = profile / "skills/agent-integration"
        personal.mkdir(parents=True)
        (personal / "SKILL.md").write_text("old installed skill")
        with patch.dict(os.environ, {"CLAUDE_CONFIG_DIR": str(profile)}), \
                patch.object(routing_attempt, "AttemptSupervisor") as owner:
            routing_attempt.run_case(output=self.root, harness="claude", model=None, case=self.case, repetition=1,
                          delegate_bin=self.candidate)
        owner.assert_not_called()
        receipt = routing_records.read_json(self.root / "review-1/receipt.json")
        self.assertEqual(receipt["reason"], "claude_candidate_shadowed_by_personal_skill")
        self.assertEqual(receipt["status"], "blocked")
        self.assertEqual((personal / "SKILL.md").read_text(), "old installed skill")

    def test_failed_catalog_still_records_attempt(self):
        candidate = self.root / "candidate"
        candidate.write_text("test candidate")
        candidate.chmod(0o700)
        capture = self.root / "capture.txt"
        capture.write_text("fixture capture")
        def capture_prerequisite(name, argv):
            if name == "delegate-catalog":
                raise RuntimeError("supervised delegate-catalog prerequisite failed")
            return capture
        with patch.object(routing_attempt, "AttemptSupervisor") as owner, patch.object(shutil, "which", return_value="/mock/bin/tool"):
            owner.return_value.processes.environment = {}
            owner.return_value.client = "/mock/bin/pueue"
            owner.return_value.daemon_path = "/mock/bin/pueued"
            owner.return_value.capture.side_effect = capture_prerequisite
            routing_attempt.run_case(output=self.root, harness="codex", model=None, case=self.case,
                          repetition=1, mode="routing", delegate_bin=candidate)
        receipt = routing_records.read_json(self.root / "review-1/receipt.json")
        self.assertEqual(receipt["status"], "blocked")
        self.assertEqual(owner.return_value.capture.call_args.args[0], "delegate-catalog")
        owner.return_value.execute.assert_not_called()
        owner.return_value.close.assert_called_once()

    def test_live_and_routing_reach_scenario_without_provider_version(self):
        capture = self.root / "capture.txt"
        capture.write_text("fixture capture")
        candidate = self.root / "candidate"
        candidate.write_text("test candidate")
        candidate.chmod(0o700)
        for repetition, mode in enumerate(("live", "routing"), 1):
            with self.subTest(mode=mode), patch.object(routing_attempt, "AttemptSupervisor") as supervisor, \
                    patch.object(shutil, "which", return_value="/mock/bin/tool"):
                owner = supervisor.return_value
                owner.client = "/mock/bin/pueue"
                owner.daemon_path = "/mock/bin/pueued"
                owner.processes.environment = {}
                owner.capture.return_value = capture
                owner.execute.return_value = {"result": "Success"}
                routing_attempt.run_case(output=self.root, harness="codex", model=None, case=self.case,
                              repetition=repetition, mode=mode, delegate_bin=candidate)
                owner.execute.assert_called_once()
                self.assertEqual([call.args[0] for call in owner.capture.call_args_list],
                                 ["git-init", "delegate-version", "delegate-catalog"])
                receipt = routing_records.read_json(self.root / f"review-{repetition}/receipt.json")
                self.assertNotIn("harness_version", receipt)
                self.assertEqual(receipt["status"], "unreviewed")

    def test_deadline_and_cleanup_failure_are_never_passes(self):
        with patch.object(routing_attempt, "AttemptSupervisor") as owner, patch.object(shutil, "which", return_value="/mock/bin/tool"):
            owner.return_value.execute.side_effect = TimeoutError()
            owner.return_value.capture.return_value = self.root / "stdout"
            (self.root / "stdout").write_text("codex version")
            routing_attempt.run_case(output=self.root, harness="codex", model=None, case=self.case, repetition=1,
                          delegate_bin=self.candidate)
        receipt = routing_records.read_json(self.root / "review-1/receipt.json")
        self.assertEqual(receipt["reason"], "supervised_deadline_exceeded")
        self.judgment(self.root / "review-1")
        with self.assertRaisesRegex(ValueError, "unsuccessful capture"):
            routing_summary.summarize(output=self.root, cases=[self.case], repetitions=1, harness="codex")

    def test_caller_queue_is_replaced_by_owned_queue(self):
        with patch.object(routing_attempt, "AttemptSupervisor") as owner, \
                patch.object(shutil, "which", return_value="/mock/bin/tool"), \
                patch.dict(os.environ, {"DELEGATE_PUEUE_CONFIG": "/user/queue.yml"}):
            instance = owner.return_value
            instance.config = self.root / "private-queue.json"
            instance.processes.environment = {}
            instance.capture.side_effect = ValueError("stop after setup")
            routing_attempt.run_case(output=self.root, harness="codex", model=None, case=self.case, repetition=1,
                          delegate_bin=self.candidate)
        self.assertNotIn("DELEGATE_PUEUE_CONFIG", owner.call_args.args[1])
        self.assertEqual(instance.processes.environment["DELEGATE_PUEUE_CONFIG"], str(instance.config))
        instance.close.assert_called_once()

    def test_missing_candidate_preserves_selection_and_summarizes_blocked(self):
        missing = self.root / "missing-candidate"
        routing_attempt.run_case(output=self.root, harness="codex", model=None, case=self.case, repetition=1, delegate_bin=missing)
        receipt = routing_records.read_json(self.root / "review-1/receipt.json")
        self.assertEqual(receipt["delegate_executable"], str(missing))
        self.assertNotIn("delegate_sha256", receipt)
        self.assertEqual(routing_summary.summarize(output=self.root, cases=[self.case], repetitions=1, harness="codex",
            delegate_bin=missing)["status"], "blocked")

    def test_renamed_candidate_gets_a_private_delegate_entry(self):
        binary = self.root / "renamed-candidate"
        binary.write_text("candidate executable")
        binary.chmod(0o700)
        with patch.object(routing_attempt, "AttemptSupervisor") as owner, patch.object(shutil, "which", return_value="/mock/bin/tool"):
            owner.return_value.capture.side_effect = ValueError("stop after setup")
            routing_attempt.run_case(output=self.root, harness="codex", model=None, case=self.case, repetition=1,
                delegate_bin=binary)
        private = self.root / "review-1/candidate-bin/delegate"
        env = owner.call_args.args[1]
        self.assertEqual(env["PATH"].split(os.pathsep)[0], str(private.parent))
        self.assertIn(str(private.parent), Path(env["BASH_ENV"]).read_text())
        self.assertFalse(private.exists())


if __name__ == "__main__":
    unittest.main()
