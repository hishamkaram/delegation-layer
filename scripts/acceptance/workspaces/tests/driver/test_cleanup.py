"""Driver cleanup authorization and receipt finalization."""

from __future__ import annotations
from pathlib import Path
import json
import tempfile
import unittest
from unittest import mock
from scripts.acceptance.testing.record_fixtures import object_at
import scripts.acceptance.workspaces.cli as driver
import scripts.acceptance.workspaces.scenarios.application as scenario_application


class ManagedWorkspaceDriverTests(unittest.TestCase):
    def test_main_keeps_context_when_scenario_fails(self):
        with tempfile.TemporaryDirectory() as temporary:
            output = Path(temporary) / "receipt.json"
            context = mock.Mock(spec=driver.WorkspaceContext)
            context.cleanup.return_value = {
                "authorized": False, "decision": "failure-evidence-retained",
                "retained_owned_directories": ["owned-fixture"],
            }
            with (
                mock.patch.object(scenario_application, "_make_context", return_value=(context, {})),
                mock.patch.object(scenario_application, "_run", side_effect=RuntimeError("injected scenario failure")),
                mock.patch.object(driver.sys.stdout, "write"),
            ):
                result = driver.main([
                    "--source-root", str(scenario_application.REPOSITORY),
                    "--output", str(output),
                ])
            self.assertEqual(result, 1)
            context.cleanup.assert_called_once_with("failed")
            receipt = json.loads(output.read_text())
            self.assertEqual(object_at(receipt, "cleanup")["retained_owned_directories"], ["owned-fixture"])

    def _main(self, run, cleanup, *, setup_cleanup=None):
        """Drive the real main with a canonical cleanup result; return exit, receipt, finalize calls."""
        with tempfile.TemporaryDirectory() as temporary:
            output = Path(temporary) / "receipt.json"
            context = mock.Mock(spec=driver.WorkspaceContext)
            context.cleanup.return_value = cleanup
            make = mock.Mock(return_value=(context, {}))
            if setup_cleanup is not None:
                failure = driver.AcceptanceSetupFailure(
                    driver.AcceptanceBlocked("fixture-unavailable"), driver.DirectoryOwner(), mock.Mock())
                failure.cleanup = mock.Mock(return_value=setup_cleanup)
                make = mock.Mock(side_effect=failure)
            finalize = driver.ReceiptFinalizer.finalize
            with (
                mock.patch.object(scenario_application, "_make_context", make),
                mock.patch.object(scenario_application, "_run", side_effect=run),
                mock.patch.object(driver.ReceiptFinalizer, "finalize", autospec=True,
                                  side_effect=finalize) as finalized,
                mock.patch.object(driver.sys.stdout, "write"),
            ):
                result = driver.main([
                    "--source-root", str(scenario_application.REPOSITORY), "--output", str(output),
                ])
            return result, json.loads(output.read_text()), [call.args[1:3] for call in finalized.call_args_list]

    @staticmethod
    def _passed(*_arguments):
        return "passed", "managed workspace fixture acceptance passed"

    @staticmethod
    def _failed(*_arguments):
        raise RuntimeError("injected scenario failure")

    @staticmethod
    def _blocked(*_arguments):
        raise driver.AcceptanceBlocked("fixture-unavailable")

    def _refusals(self):
        retained = {"retained_owned_directories": ["owned-fixture"]}
        policy = {
            "lifetime": driver.cleanup_decision("passed", lifetime_closed=False, daemon_closed=True,
                                                task_count=1, pending_process_count=0),
            "daemon": driver.cleanup_decision("passed", lifetime_closed=True, daemon_closed=False,
                                              task_count=1, pending_process_count=0),
            "processes": driver.cleanup_decision("passed", lifetime_closed=True, daemon_closed=True,
                                                 task_count=1, pending_process_count=1),
        }
        refused = [dict(authorized=allowed, decision=decision, **retained)
                   for allowed, decision in policy.values()]
        return refused + [dict(authorized=False, decision="cleanup-failed-evidence-retained",
                               error="removal failed", **retained)]

    def test_returned_cleanup_refusal_fails_a_passing_run_with_its_retained_evidence(self):
        refusals = self._refusals()
        self.assertEqual({item["decision"] for item in refusals}, {
            "managed-lifetime-closure-unproven", "private-daemon-closure-unproven",
            "process-observation-pending", "cleanup-failed-evidence-retained"})
        for cleanup in refusals:
            with self.subTest(cleanup["decision"]):
                code, receipt, calls = self._main(self._passed, cleanup)
                self.assertEqual(code, 1)
                self.assertEqual((receipt["verdict"], receipt["reason"]),
                                 ("failed", "cleanup-refused:" + cleanup["decision"]))
                self.assertEqual(receipt["cleanup"], cleanup)
                self.assertEqual(calls[-1][0], "failed")

    def test_cleanup_without_a_true_authorization_never_passes(self):
        for cleanup in ({}, {"decision": "x-y"}, {"authorized": "yes", "decision": "d"},
                        {"authorized": 1, "decision": "d"}, {"authorized": None, "decision": 7},
                        {"authorized": False, "decision": "Bad Decision/../"}):
            with self.subTest(cleanup):
                code, receipt, _calls = self._main(self._passed, cleanup)
                self.assertEqual(code, 1)
                self.assertEqual(receipt["verdict"], "failed")
                self.assertTrue(receipt["reason"].startswith("cleanup-refused:"))
        self.assertEqual(receipt["reason"], "cleanup-refused:unrecorded")

    def test_authorized_cleanup_keeps_a_pass_and_marks_the_preliminary_receipt_nonfinal(self):
        cleanup = {"authorized": True, "decision": "passed-with-closed-managed-lifetimes"}
        code, receipt, calls = self._main(self._passed, cleanup)
        self.assertEqual((code, receipt["verdict"], receipt["cleanup"]), (0, "passed", cleanup))
        self.assertEqual(len(calls), 2)
        self.assertEqual(calls[0][0], "failed")
        self.assertEqual(calls[1], ("passed", "managed workspace fixture acceptance passed"))

    def test_cleanup_refusal_preserves_a_genuine_failure_reason(self):
        for cleanup in (self._refusals()[0], {"authorized": True, "decision": "d"}):
            code, receipt, _calls = self._main(self._failed, cleanup)
            self.assertEqual(code, 1)
            self.assertEqual(receipt["reason"], "RuntimeError: injected scenario failure")

    def test_blocked_run_is_neutral_only_when_cleanup_is_authorized(self):
        authorized = {"authorized": True, "decision": "blocked-before-task-or-daemon"}
        code, receipt, _calls = self._main(self._blocked, authorized)
        self.assertEqual((code, receipt["verdict"], receipt["reason"]), (3, "BLOCKED", "fixture-unavailable"))
        code, receipt, _calls = self._main(self._blocked, self._refusals()[0])
        self.assertEqual((code, receipt["verdict"]), (1, "failed"))
        self.assertEqual(receipt["reason"], "cleanup-refused:managed-lifetime-closure-unproven")

    def test_setup_failure_block_is_neutral_only_when_its_cleanup_is_authorized(self):
        unused = {"authorized": False, "decision": "unused"}
        removed = {"authorized": True, "decision": "setup-failure-exact-root-removed",
                   "removed_owned_directories": ["setup"]}
        code, receipt, _calls = self._main(self._passed, unused, setup_cleanup=removed)
        self.assertEqual((code, receipt["verdict"], receipt["cleanup"]), (3, "BLOCKED", removed))
        retained = {"authorized": False, "decision": "setup-cleanup-failed-evidence-retained",
                    "error": "removal failed", "retained_owned_directories": ["setup"]}
        code, receipt, _calls = self._main(self._passed, unused, setup_cleanup=retained)
        self.assertEqual((code, receipt["verdict"], receipt["cleanup"]), (1, "failed", retained))
        self.assertEqual(receipt["reason"], "cleanup-refused:setup-cleanup-failed-evidence-retained")

    def test_failure_finalizer_writes_bounded_receipt_and_retains_on_failure(self):
        with tempfile.TemporaryDirectory() as temporary:
            output = Path(temporary) / "receipt.json"
            finalizer = driver.ReceiptFinalizer(
                output, ["acceptance/workspaces/cli.py", "--scenario", "lifecycle"],
                {"driver": Path(driver.__file__)},
            )
            finalizer.set_source_manifest({"status": "complete", "files": []})
            finalizer.set_details(failure={"message": "fixture failed"})
            finalizer.finalize(
                "failed",
                "failure-evidence-retained",
                {
                    "authorized": False,
                    "decision": "failure-evidence-retained",
                    "retained_owned_directories": [".dl-workspaces-example"],
                },
            )
            receipt = json.loads(output.read_text())
            self.assertEqual(receipt["verdict"], "failed")
            self.assertEqual(object_at(receipt, "cleanup")["authorized"], False)
            self.assertEqual(object_at(receipt, "cleanup")["decision"], "failure-evidence-retained")
            self.assertLess(output.stat().st_size, driver.MAX_RECEIPT_BYTES)
            self.assertEqual(finalizer.write_count, 1)

    def test_partial_setup_cleanup_uses_exact_owner_after_receipt_phase(self):
        with tempfile.TemporaryDirectory() as temporary:
            parent = Path(temporary)
            base = parent / ".dl-setup"
            base.mkdir(mode=0o700)
            owner = driver.DirectoryOwner()
            root_token = owner.adopt_created("setup root", base, parent)
            owner.create("setup child", base / "child", base)
            failure = driver.AcceptanceSetupFailure(
                driver.AcceptanceBlocked("fixture-unavailable"), owner, root_token,
            )
            cleanup = failure.cleanup()
            self.assertEqual(cleanup["authorized"], True)
            self.assertFalse(base.exists())

    def test_cleanup_retention_policy(self):
        self.assertEqual(
            driver.cleanup_decision(
                "passed", lifetime_closed=True, daemon_closed=True,
                task_count=2, pending_process_count=0,
            ),
            (True, "passed-with-closed-managed-lifetimes"),
        )
        self.assertEqual(
            driver.cleanup_decision(
                "failed", lifetime_closed=True, daemon_closed=True,
                task_count=2, pending_process_count=0,
            ),
            (False, "failure-evidence-retained"),
        )
        self.assertEqual(
            driver.cleanup_decision(
                "BLOCKED", lifetime_closed=True, daemon_closed=True,
                task_count=0, pending_process_count=0,
            ),
            (True, "blocked-before-task-or-daemon"),
        )
        self.assertEqual(
            driver.cleanup_decision(
                "failed", lifetime_closed=True, daemon_closed=True,
                task_count=2, pending_process_count=1,
            ),
            (False, "process-observation-pending"),
        )


if __name__ == "__main__":
    unittest.main()
