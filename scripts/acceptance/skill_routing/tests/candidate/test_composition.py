"""Prepared context composition through launch and summary."""

import json
import os
from pathlib import Path
import shutil
from unittest.mock import patch

from scripts.acceptance.skill_routing import candidate_context as candidate
from scripts.acceptance.skill_routing import transcript as run_evidence
from scripts.acceptance.skill_routing import attempt as routing_attempt
from scripts.acceptance.skill_routing import records as routing_records
from scripts.acceptance.skill_routing import source as routing_source
from scripts.acceptance.skill_routing import summary as routing_summary
from scripts.acceptance.skill_routing.tests.candidate.fixture import CandidateCase


class CompositionTests(CandidateCase):
    def test_native_scratch_is_owned_outside_workspace_and_state_and_cleaned_on_setup_failure(self):
        executable = self.root / "delegate"
        executable.write_text("#!/bin/sh\nexit 0\n")
        executable.chmod(0o700)
        observed = []
        def refuse_setup(run, environment, _ownership, *, state_root):
            scratch = Path(environment["TMPDIR"])
            observed.append(scratch)
            self.assertTrue(scratch.is_dir())
            self.assertFalse(scratch.is_relative_to(run / "workspace"))
            self.assertFalse(scratch.is_relative_to(state_root))
            raise FileNotFoundError("fixture stops before any native process")
        with patch.object(routing_attempt, "_candidate_shadow_reason", return_value=None), \
                patch.object(shutil, "which", return_value="/mock/codex"), \
                patch.object(routing_attempt, "AttemptSupervisor", side_effect=refuse_setup):
            receipt = routing_attempt.run_case(output=self.root, harness="codex", model=None,
                                   case={"name": "scratch", "prompt": "Local work", "external": False},
                                   repetition=1, mode="routing", delegate_bin=executable)
        self.assertEqual(receipt["status"], "blocked")
        self.assertEqual(len(observed), 1)
        self.assertFalse(observed[0].exists())

    def test_only_prepared_codex_owns_empty_shell_startup_and_cleanup_preserves_native_profile(self):
        executable = self.root / "delegate"
        executable.write_text("#!/bin/sh\nexit 0\n")
        executable.chmod(0o700)
        observed = []
        for harness, prepared in (("codex", True), ("codex", False), ("claude", True), ("claude", False)):
            def refuse_setup(run, environment, _ownership, *, state_root):
                self.assertEqual(environment["HOME"], "/native/home")
                self.assertEqual(environment["CODEX_HOME"], "/native/codex-profile")
                if prepared and harness == "codex":
                    directory = Path(environment["ZDOTDIR"])
                    observed.append(directory)
                    self.assertEqual(directory, run / "native-shell")
                    self.assertEqual(list(directory.iterdir()), [])
                    self.assertFalse(directory.is_relative_to(run / "workspace"))
                    self.assertFalse(directory.is_relative_to(state_root))
                else:
                    self.assertEqual(environment["ZDOTDIR"], "/native/zsh-startup")
                    self.assertFalse((run / "native-shell").exists())
                raise FileNotFoundError("fixture stops before native launch")
            with self.subTest(harness=harness, prepared=prepared), \
                    patch.dict(os.environ, {"HOME": "/native/home", "CODEX_HOME": "/native/codex-profile",
                                                "ZDOTDIR": "/native/zsh-startup"}), \
                    patch.object(routing_attempt, "_candidate_shadow_reason", return_value=None), \
                    patch.object(shutil, "which", return_value="/mock/native"), \
                    patch.object(routing_attempt, "AttemptSupervisor", side_effect=refuse_setup):
                receipt = routing_attempt.run_case(output=self.root, harness=harness, model=None,
                                       case={"name": harness + "-" + str(prepared), "prompt": "Local work", "external": False},
                                       repetition=1, routing_context=True, prepared_context=prepared, delegate_bin=executable)
                self.assertEqual(receipt["status"], "blocked")
                self.assertEqual(os.environ["ZDOTDIR"], "/native/zsh-startup")
        self.assertEqual(len(observed), 1)
        self.assertFalse(observed[0].exists())

    def test_local_composite_still_requires_full_candidate_load_during_capture_and_summary(self):
        executable = self.root / "delegate"
        executable.write_text("#!/bin/sh\nexit 0\n")
        executable.chmod(0o700)
        capture = self.root / "capture.txt"
        capture.write_text("controlled metadata fixture")
        case = {"name": "composite", "prompt": "Plan and research the correction.",
                "external": False, "require_candidate_read": True}
        observation = {"candidate_read": True, "read_required": True}
        prepared = candidate.PreparedContext((), routing_source.SKILL / "SKILL.md", {
            "candidate_skill": str(routing_source.SKILL / "SKILL.md"),
            "visible_skill_comparison": "baseline-with-target-replaced",
        })
        with patch.object(routing_attempt, "_candidate_shadow_reason", return_value=None), \
                patch.object(shutil, "which", return_value="/mock/codex"), \
                patch.object(routing_attempt, "AttemptSupervisor") as supervisor, \
                patch.object(candidate, "prepare", return_value=prepared), \
                patch.object(run_evidence, "verify_run", return_value=observation) as verify:
            owner = supervisor.return_value
            owner.processes.environment = {}
            owner.capture.return_value = capture
            owner.execute.return_value = {"result": "Success"}
            captured = routing_attempt.run_case(output=self.root, harness="codex", model=None, case=case, repetition=1,
                                    routing_context=True, prepared_context=True, delegate_bin=executable)
            self.assertTrue(verify.call_args.kwargs["require_read"])
            run = self.root / "composite-1"
            self.assertEqual(captured["prepared_controls"]["shell_startup_directory"], str(run / "native-shell"))
            self.assertFalse((run / "native-shell").exists())
            self.assertNotIn("shell_startup_directory", prepared.evidence)
            for name in ("prepared-discovery-context", "prepared-native-context"):
                directory = run / name
                directory.mkdir()
                (directory / "stdout.txt").write_text(json.dumps(self.context([str(routing_source.SKILL / "SKILL.md")])))
            routing_records.write_json(run / "judgment.json", {"status": "passed", "receipt_sha256": routing_records.digest(run / "receipt.json"),
                                                    "evidence": "Controlled capture/summary policy test fixture."})
            routing_summary.summarize(output=self.root, harness="codex", cases=[case], repetitions=1,
                          routing_context=True, prepared_context=True)
            self.assertEqual(verify.call_count, 2)
            self.assertTrue(verify.call_args.kwargs["require_read"])

    def test_unrelated_skill_change_has_actionable_static_receipt_before_paid_execution(self):
        executable = self.root / "delegate"
        executable.write_text("#!/bin/sh\nexit 0\n")
        executable.chmod(0o700)
        capture = self.root / "capture.txt"
        capture.write_text("controlled metadata fixture")
        with patch.object(routing_attempt, "_candidate_shadow_reason", return_value=None), \
                patch.object(shutil, "which", return_value="/mock/codex"), \
                patch.object(routing_attempt, "AttemptSupervisor") as supervisor, \
                patch.object(candidate, "prepare", side_effect=candidate.PreparedSkillConfigurationChanged("PRIVATE_CANARY")):
            owner = supervisor.return_value
            owner.processes.environment = {}
            owner.capture.return_value = capture
            receipt = routing_attempt.run_case(output=self.root, harness="codex", model=None,
                                   case={"name": "strict-context", "prompt": "Plan the correction.", "external": False},
                                   repetition=1, routing_context=True, prepared_context=True, delegate_bin=executable)
            owner.execute.assert_not_called()
            self.assertEqual((receipt["status"], receipt["reason"]), ("blocked", "prepared_skill_config_replaced"))
            self.assertEqual(receipt["guidance"], "Prepare a dedicated native context that preserves unrelated visible skills.")
            self.assertNotIn("PRIVATE_CANARY", json.dumps(receipt))
