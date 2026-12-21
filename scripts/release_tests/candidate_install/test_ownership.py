"""Bootstrap ownership evidence across setup and observation faults."""

from __future__ import annotations

from pathlib import Path
import os
import sys
import unittest
from unittest import mock

repository_root = str(Path(__file__).resolve().parents[3])
if repository_root not in sys.path:
    sys.path.insert(0, repository_root)

from scripts.acceptance.directories import operations as operations
from scripts.acceptance.private_cli import supervisor as supervisor
from scripts.acceptance.private_cli.packaged_defaults import InstalledBootstrap
from scripts.release_verification.candidate_install import bootstrap as bootstrap
from scripts.acceptance.evidence.source import VerificationError
from scripts.release_tests.candidate_install.probe import ROOT_ID, TASK_ID, ProbeCase


class OwnershipTests(ProbeCase):
    """One local owner lifetime: failures retain and release every pin; only a verified turn removes."""

    def test_a_shutdown_interrupt_through_the_real_core_releases_the_owner_and_keeps_the_ledger(self):
        self.on_spawn = self.config_on_spawn
        with mock.patch.object(supervisor, "authorize_managed_lifetime_closure", side_effect=KeyboardInterrupt):
            self.call(KeyboardInterrupt)
        facts = self.facts()
        self.assertEqual(len(self.spawns), 1)
        self.assertEqual(facts["failure"]["type"], "PermissionError")
        self.assertEqual(facts["cleanup_failures"], [{"type": "KeyboardInterrupt", "interrupted": True}])
        (pending,) = facts["unresolved_ownership"]
        self.assertTrue(Path(pending["config"]).is_file())
        self.assertEqual(facts["root_disposition"], "retained")
        root = self.locations["bootstrap_root"]
        self.assertTrue(all((root / name).is_dir() for name in ("c", "h", "p", "w", "r")))

    def test_a_diagnostics_fault_after_shutdown_still_releases_the_owner(self):
        self.on_spawn = self.config_on_spawn
        with mock.patch.object(supervisor, "authorize_managed_lifetime_closure",
                               side_effect=RuntimeError("closure incomplete")), \
                mock.patch.object(bootstrap, "private_shutdown_evidence", side_effect=LookupError("diagnostics")):
            self.call(LookupError)
        self.assertEqual(self.facts()["failure"]["type"], "PermissionError")
        self.assertEqual(self.facts()["root_disposition"], "retained")
        self.assertTrue(self.locations["bootstrap_root"].is_dir())
        self.assertEqual(self.facts().get("unresolved_ownership"), [self.dispatched_record()])

    def test_a_first_entry_diagnostics_fault_keeps_every_later_entry_recorded(self):
        expected = []

        def two_dispatches(installed, ledger):
            expected.extend(self.entry(installed, ledger, name, task_ids=[task], config=False)
                            for name, task in (("first", TASK_ID), ("second", ROOT_ID)))
            raise RuntimeError("dispatch fault")

        with self.core(two_dispatches), \
                mock.patch.object(bootstrap, "private_shutdown_evidence", side_effect=LookupError("first entry")):
            error = self.call(LookupError)
        self.assertIsInstance(error.__context__, RuntimeError)
        facts = self.facts()
        self.assertEqual(facts["failure"], {"type": "RuntimeError", "message": "dispatch fault"})
        self.assertEqual(len(facts["cleanup_failures"]), 2)
        self.assertEqual(self.published(), expected)

    def test_a_shutdown_interrupt_with_a_diagnostics_fault_keeps_the_record_and_the_interrupt(self):
        self.on_spawn = self.config_on_spawn
        with mock.patch.object(supervisor, "authorize_managed_lifetime_closure", side_effect=KeyboardInterrupt), \
                mock.patch.object(bootstrap, "private_shutdown_evidence", side_effect=LookupError("diagnostics")):
            error = self.call(LookupError)
        self.assertIsInstance(error.__context__, KeyboardInterrupt)
        facts = self.facts()
        self.assertEqual(facts["cleanup_failures"], [{"type": "KeyboardInterrupt", "interrupted": True}])
        self.assertEqual(facts.get("unresolved_ownership"), [self.dispatched_record()])

    def test_an_immediate_interrupt_with_a_diagnostics_fault_keeps_the_record_and_the_interrupt(self):
        expected = []

        def interrupted(installed, ledger):
            expected.append(self.entry(installed, ledger, "dispatched", task_ids=[TASK_ID], config=True))
            raise KeyboardInterrupt

        with self.core(interrupted), \
                mock.patch.object(bootstrap, "private_shutdown_evidence", side_effect=LookupError("diagnostics")):
            error = self.call(LookupError)
        self.assertIsInstance(error.__context__, KeyboardInterrupt)
        self.assertEqual(self.published(), expected)
        self.assertEqual(self.facts()["status"], "interrupted")

    def test_a_completed_observation_still_drops_an_untouched_registration(self):
        expected = []

        def mixed(installed, ledger):
            self.entry(installed, ledger, "untouched", task_ids=[], config=False)
            expected.append(self.entry(installed, ledger, "dispatched", task_ids=[TASK_ID], config=False))
            raise RuntimeError("dispatch fault")

        with self.core(mixed):
            error = self.call(VerificationError)
        self.assertEqual(error.code, "candidate_bootstrap_unresolved")
        self.assertEqual(self.published(), expected)
        self.assertIn("evidence", self.facts()["unresolved_ownership"][0])

    def test_an_untouched_registration_alone_is_no_unresolved_ownership(self):
        def untouched(installed, ledger):
            self.entry(installed, ledger, "untouched", task_ids=[], config=False)
            raise RuntimeError("dispatch fault")

        with self.core(untouched):
            error = self.call(VerificationError)
        self.assertEqual(error.code, "candidate_bootstrap_failed")
        self.assertNotIn("unresolved_ownership", self.facts())

        def interrupted(installed, ledger):
            self.entry(installed, ledger, "untouched", task_ids=[], config=False)
            raise KeyboardInterrupt

        with self.core(interrupted):
            self.call(KeyboardInterrupt)
        self.assertEqual(self.facts()["unresolved_ownership"], [])

    def test_a_root_creation_fault_records_only_the_intent(self):
        absent = self.tree.root / "absent-parent"
        self.probe = bootstrap.InstalledBootstrapProbe(receipt=self.receipt, locations=self.locations, parent=absent)
        error = self.call(VerificationError)
        self.assertEqual(error.code, "candidate_bootstrap_failed")
        facts = self.facts()
        self.assertEqual((facts["parent"], facts["root"]), (str(absent), str(self.locations["bootstrap_root"])))
        self.assertNotIn("root_identity", facts)
        self.assertEqual(facts["failure"]["type"], "RuntimeError")
        self.assertFalse(self.locations["bootstrap_root"].exists())
        self.assertEqual(self.spawns, [])

    def test_the_creation_identity_survives_a_replaced_root_and_the_release_fault_keeps_the_primary(self):
        original = []

        def setup_fault(*_args):
            original.append(self.replace_root())
            raise RuntimeError("setup fault")

        with mock.patch.object(bootstrap, "install_pi_fixture", setup_fault):
            error = self.call(VerificationError)
        self.assertEqual(error.code, "candidate_bootstrap_failed")
        facts = self.facts()
        self.assertEqual(facts.get("root_identity", {}).get("inode"), original[0])
        self.assertNotEqual(self.locations["bootstrap_root"].stat().st_ino, original[0])
        self.assertEqual(facts["failure"], {"type": "RuntimeError", "message": "setup fault"})
        self.assertIn("release_failure", facts)
        self.assertEqual(self.spawns, [])

    def test_a_release_fault_never_replaces_a_cleanup_interrupt(self):
        def replaced_then_config(env):
            self.replace_root()
            self.config_on_spawn(env)

        self.on_spawn = replaced_then_config
        with mock.patch.object(supervisor, "authorize_managed_lifetime_closure", side_effect=KeyboardInterrupt):
            self.call(KeyboardInterrupt)
        self.assertIn("release_failure", self.facts())
        self.assertEqual(self.facts()["cleanup_failures"], [{"type": "KeyboardInterrupt", "interrupted": True}])

    def verified(self, outcome=None):
        result = InstalledBootstrap(
            root_id=ROOT_ID, task_id=TASK_ID, delegate=self.target.binaries.delegate, runner=self.target.binaries.delegate_run,
            client=self.target.binaries.pueue, daemon=self.target.binaries.pueued, outcome="committed", worker_result="success",
            termination_cause="completed", scope_empty=True)

        def run(installed, ledger):
            self.make_state(installed)
            if outcome is not None:
                outcome(installed)
            return result
        return self.core(run)

    def test_a_partial_success_removal_fault_retains_and_consumes_each_pin_once(self):
        def replace_responses(installed):
            os.rename(installed.response_directory, self.tree.root / "moved-responses")
            installed.response_directory.mkdir()

        with self.verified(replace_responses):
            error = self.call(VerificationError)
        self.assertEqual(error.code, "candidate_bootstrap_cleanup_failed")
        facts = self.facts()
        self.assertEqual((facts["status"], facts["root_disposition"]), ("cleanup-failed", "retained"))
        self.assertIn("disposal_failure", facts)
        self.assertNotIn("release_failure", facts)
        self.assertTrue(self.locations["bootstrap_root"].is_dir())

    def test_an_interrupted_success_removal_releases_every_unconsumed_pin(self):
        real = operations.remove_owned_directory
        calls = []

        def interrupt_second(token, deadline=None):
            calls.append(token.label)
            if len(calls) == 2:
                raise KeyboardInterrupt
            return real(token, deadline) if deadline is not None else real(token)

        with self.verified(), mock.patch.object(operations, "remove_owned_directory", interrupt_second):
            self.call(KeyboardInterrupt)
        facts = self.facts()
        self.assertEqual(facts.get("root_disposition"), "incomplete")
        self.assertNotIn("release_failure", facts)
        self.assertTrue(self.locations["bootstrap_root"].is_dir())
        self.assertEqual(self.spawns, [])


if __name__ == "__main__":
    unittest.main()
