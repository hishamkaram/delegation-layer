"""Warm daemon replacement, queue ownership, and completion while work is live."""

import unittest
from unittest.mock import patch
from unittest.mock import Mock
from scripts.acceptance.evidence.files import write_json
from scripts.acceptance.tasks import publication
from scripts.acceptance.private_cli.upgrade import abandon
from scripts.acceptance.private_cli.upgrade import history as upgrade_history
from scripts.acceptance.private_cli.upgrade import live as upgrade_live
from scripts.acceptance.private_cli.upgrade import recovery
from scripts.acceptance.private_cli.fixture.tests.installation import materialize_supervisor_pair
from scripts.acceptance.private_cli.fixture.upgrade import require_probe_launches, write_probe_brief
from scripts.acceptance.private_cli.upgrade.tests.fixture import InstalledCase


class WarmUpgradeTests(InstalledCase):
    def test_committed_collection_uses_the_bound_closure_reader_for_its_exact_task(self):
        task_id = "f" * 32
        reader = Mock(return_value={"tasks": {task_id: {"launches": [{"pid": 42}]}}})
        _, collect = recovery._upgrade_task_operations(
            attempted_task_ids=[task_id], capture_root=None, delegate=self.root / "delegate", env={},
            evidence={"tasks": [task_id]}, receipts=self.root, run_receipt=Mock(), state=self.state,
            workspace=self.root, closure_reader=reader,
        )
        with patch.object(recovery, "run_json", side_effect=[{}, {"outcome": {"verdict": "committed"}}]):
            closure = collect({"task_id": task_id}, "already-finished")
        reader.assert_called_once_with(self.state, (task_id,))
        self.assertEqual(closure["tasks"][task_id]["launches"], [{"pid": 42}])

    def test_upgrade_turns_exclude_preflight_and_reject_a_second_or_unregistered_process(self):
        gate = self.root / "gate"
        nonce = "d" * 32
        probe = write_probe_brief(self.root / "probe", nonce, wait=True)
        self.assertIn("DELEGATE_PRIVATE_UPGRADE_WAIT", probe.read_text())
        require_probe_launches(gate, nonce)
        log = self.root / "gate.upgrade-launches"
        log.write_text(nonce + "\t123\n")
        first = [{"pid": 121}, {"pid": 123}]
        second = [{"pid": 125}]
        self.assertEqual(require_probe_launches(gate, nonce, first), (123,))
        with self.assertRaisesRegex(RuntimeError, "registered"):
            require_probe_launches(gate, nonce, second)
        with self.assertRaisesRegex(RuntimeError, "nonce"):
            require_probe_launches(gate, "f" * 32, first)
        with self.assertRaisesRegex(RuntimeError, "refused"):
            require_probe_launches(gate, nonce)
        with log.open("a") as stream:
            stream.write(nonce + "\t125\n")
        with self.assertRaisesRegex(RuntimeError, "count"):
            require_probe_launches(gate, nonce, first)
        self.assertEqual(require_probe_launches(gate, nonce, first, second), (123, 125))

    def test_blocked_dispatch_requires_store_absence_and_preserves_unresolved_cleanup(self):
        pending = []
        requests = []
        dispatch, _ = recovery._upgrade_task_operations(
            attempted_task_ids=pending, capture_root=None, delegate=self.root / "delegate", env={},
            evidence={"tasks": []}, receipts=self.root, run_receipt=Mock(), state=self.state, workspace=self.root,
        )

        def refuse(_delegate, _env, args, **options):
            self.assertEqual(options["expected"], (2,))
            task_id = args[args.index("--id") + 1]
            requests.append(task_id)
            if len(requests) == 2:
                (self.state / "tasks" / task_id).mkdir(parents=True)
            return {"task_id": task_id, "task_record": "unknown", "admission": "unknown",
                    "failure": {"stage": "start-supervisor", "code": "supervisor_setup_failed"}}

        with patch.object(recovery, "run_json", side_effect=refuse):
            dispatch(self.root / "delegate", "blocked", self.root / "brief", expect_blocked=True)
            self.assertEqual(pending, [])
            with self.assertRaisesRegex(RuntimeError, "before creating"):
                dispatch(self.root / "delegate", "contradiction", self.root / "brief", expect_blocked=True)
        self.assertEqual(pending, [requests[1]])

    def test_abandonment_requires_exact_release_without_installation_or_readiness(self):
        operation_id = "upgrade-v1:" + "d" * 32
        report = {"operation_id": operation_id, "mode": "operation_required", "phase": "draining", "abandoned": True}
        control = {"state": "upgrade_abandoned", "next_action": "inspect_supervisor_status", "upgrade": report}
        abandon.require_released({"supervisor_control": control}, operation_id)
        for change in ({"operation_id": "upgrade-v1:" + "e" * 32}, {"completed": True}, {"abandoned": False},
                       {"phase": "authorized"},
                       {"mode": "reactive"}, {"completion_command": ["delegate"]}):
            with self.subTest(change=change), self.assertRaises(RuntimeError):
                abandon.require_released({"supervisor_control": {**control, "upgrade": {**report, **change}}},
                                         operation_id)
        with self.assertRaisesRegex(RuntimeError, "readiness"):
            abandon.require_released({"supervisor_control": control, "status": "owner_ready"}, operation_id)

    def test_abandonment_retries_only_same_pending_operation(self):
        operation_id = "upgrade-v1:" + "d" * 32
        report = {"operation_id": operation_id, "mode": "operation_required", "phase": "draining"}
        pending = {"state": "blocked", "next_action": "repeat_supervisor_ensure_owner", "upgrade": report}
        released = {"state": "upgrade_abandoned", "next_action": "inspect_supervisor_status",
                    "upgrade": {**report, "abandoned": True}}
        args = ["--abandon-upgrade", operation_id]
        attempts = []

        def reply(_delegate, _env, arguments, *, receipt, deadline, **_options):
            self.assertEqual(arguments, [*args, "--json"])
            attempts.append(deadline)
            write_json(receipt, {"exit_code": 3 if len(attempts) == 1 else 0}, replace=True)
            return {"supervisor_control": pending if len(attempts) == 1 else released}

        with patch.object(abandon, "run_json", side_effect=reply):
            abandon.await_release(self.root / "delegate", {}, args, self.root, operation_id, capture_root=None)
            self.assertEqual(attempts, [attempts[0], attempts[0]])
            attempts.clear()
            pending["upgrade"] = {**report, "operation_id": "upgrade-v1:" + "e" * 32}
            with self.assertRaisesRegex(RuntimeError, "replaced"):
                abandon.await_release(self.root / "delegate", {}, args, self.root, operation_id, capture_root=None)
            self.assertEqual(len(attempts), 1)

    def test_warm_queue_identity_requires_one_exact_running_receipt(self):
        task_id = "c" * 32
        directory = self.state / "tasks" / task_id
        directory.mkdir(parents=True)
        write_json(directory / "supervisor.ref.json", {
            "task_id": task_id, "label": "delegate-exact-task", "numeric_task_id": 7,
        })
        row = {"id": 7, "label": "delegate-exact-task", "status": {"Running": {}}}
        options = (self.state, {"task_id": task_id}, self.libexec / "pueue", self.root / "config", {}, None)
        with patch.object(upgrade_live, "pueue_snapshot", return_value={"tasks": {"7": row}}):
            upgrade_live._require_one_warm_queue_identity(*options)
        for rows in ({}, {"7": {**row, "id": 8}}, {"7": {**row, "status": {"Stashed": {}}}},
                     {"7": row, "8": {**row, "id": 8}}):
            with self.subTest(rows=rows), \
                    patch.object(upgrade_live, "pueue_snapshot", return_value={"tasks": rows}), \
                    self.assertRaisesRegex(RuntimeError, "exactly one matching running"):
                upgrade_live._require_one_warm_queue_identity(*options)

    def _warm_removal_case(self, fault=""):
        old_delegate = self.root / "old-delegate"
        old_delegate.write_text("owned fixture source\n")
        historical = self.state / "tasks" / ("d" * 32)
        historical.mkdir(parents=True)
        (historical / "outcome.json").write_text("committed fixture evidence\n")
        history = publication.snapshot(historical)
        original = "a" * 32
        fresh = "b" * 32
        successor = "e" * 32
        operation_id = "upgrade-v1:" + "f" * 32
        client = self.root / "current" / "libexec" / "pueue"
        client.parent.mkdir(parents=True)
        materialize_supervisor_pair(client.parent)
        gate = self.root / "release-gate"
        cohorts = [Mock(spec=["assert_live", "close"]), Mock(spec=["assert_live", "close"])]
        responses = []
        ensure_calls = []
        expected_exits = []
        collect = Mock()

        def dispatch(binary, name, _brief):
            task_id = {"upgrade-live-original": original, "upgrade-live-fresh": fresh,
                       "upgrade-after-handoff": successor}[name]
            if task_id == fresh:
                self.assertEqual(binary, self.root / "candidate")
                self.assertFalse(old_delegate.exists())
                self.assertFalse(self.libexec.exists())
                write_json(self.supervisor / "ordinary-scheduling.json", {"supervisor": {
                    "client_executable": str(client), "daemon_executable": str(client.parent / "pueued"),
                }})
            directory = self.state / "tasks" / task_id
            directory.mkdir(parents=True)
            for record in ("task.json", "meta.json", "submit.json", "supervisor.ref.json"):
                (directory / record).write_text("immutable original input: " + record)
            if task_id == successor:
                self.assertEqual(collect.call_count, 2, "successor admitted before old tasks closed")
                self.assertEqual(len(ensure_calls), 3, "successor admitted before explicit handoff")
                write_json(directory / "meta.json", {"supervisor_config": {
                    "client_executable": str(client), "daemon_executable": str(client.parent / "pueued"),
                }}, replace=True)
            write_json(directory / "supervisor.ref.json", {
                "task_id": task_id, "label": "delegate-" + task_id, "numeric_task_id": len(responses) + 1,
            }, replace=True)
            response = {"task_id": task_id}
            responses.append(response)
            return response

        def remove_old():
            self.assertEqual(len(responses), 1)
            for member in self.libexec.iterdir():
                member.unlink()
            self.libexec.rmdir()
            old_delegate.unlink()

        def ensure(_binary, _env, arguments, **_kwargs):
            self.assertEqual(arguments[-3:], ["supervisor", "ensure-owner", "--json"])
            self.assertFalse(old_delegate.exists())
            self.assertEqual(len(responses), 2, "ensure-owner ran before ordinary dispatch recovered")
            if fault == "not ready":
                return {"status": "unknown"}
            if fault == "provenance":
                (self.supervisor / "daemon.identity.json").write_text("changed provenance")
            ensure_calls.append(arguments)
            expected_exits.append(_kwargs.get("expected", (0,)))
            if len(ensure_calls) <= 2:
                self.assertEqual(collect.call_count, 0, "drain proof ran after task release")
                report = {"operation_id": operation_id, "mode": "reactive", "phase": "draining"}
                if fault == "operation" and len(ensure_calls) == 2:
                    report["operation_id"] = "upgrade-v1:" + "0" * 32
                if fault == "premature completion":
                    report["completed"] = True
                return {"supervisor_control": {"state": "blocked", "active_work": "present",
                        "migration_readiness": "blocked", "next_action": "wait_for_legacy_work",
                        "upgrade": report}}
            self.assertEqual(collect.call_count, 2, "handoff attempted before task collection/closure")
            current = {**self.binding, "client_executable": str(client),
                       "daemon_executable": str(client.parent / "pueued")}
            write_json(self.supervisor / "supervisor.identity.json", {"schema_version": 1, "binding": current},
                       replace=True)
            write_json(self.supervisor / "daemon.identity.json", {
                "executable_identity": "installed-path-v1", "executable": str(client.parent / "pueued")},
                       replace=True)
            return {"supervisor_control": {"state": "migrated", "next_action": "retry_dispatch", "upgrade": {
                "operation_id": operation_id, "mode": "reactive", "phase": "migrating", "completed": True,
            }}}

        def queue(*_args, **_kwargs):
            return {"tasks": {str(index): {"id": index, "label": "delegate-" + response["task_id"],
                                           "status": {"Running": {}}}
                              for index, response in enumerate(responses, start=1)}}

        def daemon_evidence(_config):
            changed = (fault == "daemon replaced" and not old_delegate.exists()
                       or fault == "drain replaced" and bool(ensure_calls))
            return (54321 if changed else 12345, None, None)

        with patch.object(upgrade_live, "run_json", side_effect=ensure), \
                patch.object(upgrade_live, "_upgrade_live_leases", return_value=[{"owned": "lease"}]), \
                patch.object(upgrade_live.LiveFIFOLeaseCohort, "acquire", side_effect=cohorts), \
                patch.object(upgrade_live, "private_shutdown_evidence", side_effect=daemon_evidence), \
                patch.object(upgrade_live, "private_daemon_process_gone", return_value=True) as predecessor_gone, \
                patch.object(upgrade_live, "pueue_snapshot", side_effect=queue):
            options = dict(brief=self.root / "brief", capture_root=None, client=client, collect=collect,
                           config=self.root / "config", delegate=self.root / "candidate", dispatch=dispatch,
                           env={}, gate=gate, historical_directory=historical, history=history,
                           memo_ledger=upgrade_history.ClosureMemoLedger(),
                           lease_nonce="c" * 32, old_delegate=old_delegate, old_libexec=self.libexec,
                           receipts=self.root, remove_old_package=remove_old, state=self.state,
                           waiter_directory=self.root / "waiters")
            if fault:
                reason = {"not ready": "omitted supervisor control", "provenance": "changed daemon provenance",
                          "operation": "replaced its operation", "premature completion": "did not block",
                          "daemon replaced": "replaced the original daemon",
                          "drain replaced": "replaced the original daemon"}[fault]
                with self.assertRaisesRegex(RuntimeError, reason):
                    upgrade_live.prove_live_package_removal(**options)
                self.assertTrue(gate.exists(), "unproven task closure removed its release gate")
                collect.assert_not_called()
            else:
                evidence = upgrade_live.prove_live_package_removal(**options)
                self.assertEqual(evidence["original_task"], original)
                self.assertEqual(evidence["fresh_task"], fresh)
                self.assertEqual(evidence["successor_task"], successor)
                self.assertEqual(evidence["upgrade_operation_id"], operation_id)
                self.assertTrue(evidence["active_task_survived"])
                self.assertTrue(evidence["first_recovery_by_dispatch"])
                self.assertTrue(evidence["installed_pair_handoff_completed"])
                self.assertTrue(evidence["predecessor_native_pid_absent"])
                self.assertEqual(predecessor_gone.call_args.args[0], 12345)
                self.assertFalse(gate.exists())
                self.assertEqual(collect.call_count, 3)
                self.assertEqual(expected_exits, [(3,), (3,), (0, 3)])
                self.assertGreaterEqual(cohorts[0].assert_live.call_count, 2)
                self.assertEqual(publication.snapshot(historical), history)
            cohorts[0].close.assert_called_once()
            cohorts[1].close.assert_called_once()

    def test_live_package_removal_preserves_authority_and_releases_owned_gate_after_collection(self):
        self._warm_removal_case()

    def test_live_package_removal_refuses_false_readiness_and_preserves_cleanup_evidence(self):
        self._warm_removal_case("not ready")

    def test_live_package_removal_detects_daemon_provenance_rewrite(self):
        self._warm_removal_case("provenance")

    def test_live_package_removal_rejects_operation_replacement(self):
        self._warm_removal_case("operation")

    def test_live_package_removal_rejects_completion_while_tasks_are_live(self):
        self._warm_removal_case("premature completion")

    def test_live_package_removal_detects_unrecorded_warm_daemon_replacement(self):
        self._warm_removal_case("daemon replaced")

    def test_live_package_removal_detects_unrecorded_drain_daemon_replacement(self):
        self._warm_removal_case("drain replaced")

    def _proactive_upgrade_case(self, fault=""):
        operation_id = "upgrade-v1:" + "e" * 32
        config = self.supervisor / "pueue.yml"
        config.write_text("owned fixture configuration\n")
        journal = self.state / "infrastructure"
        journal.mkdir()
        fence = self.supervisor / "bootstrap.pending"
        arguments = ["--root", str(self.state), "supervisor", "ensure-owner"]
        completed = False
        historical_pid = 18002
        calls = []

        def response(next_action, *, complete=False):
            report = {"operation_id": operation_id, "mode": "operation_required",
                      "phase": "migrating" if complete else "awaiting_installation"}
            if complete:
                report["completed"] = True
            else:
                report["completion_command"] = ["delegate", *arguments, "--complete-upgrade", operation_id,
                                                "--refresh-owner", "--json"]
            return {"supervisor_control": {"next_action": next_action, "upgrade": report,
                    "state": "migrated" if complete else "upgrade_prepared"}}

        def run_control(_delegate, _env, actual, **_options):
            nonlocal completed, historical_pid
            calls.append(actual)
            if actual[-2:] == ["status", "--json"]:
                self.assertFalse(completed)
                return response("install_then_complete_upgrade")
            if "--prepare-upgrade" in actual:
                fence.write_text("prepared; explicit completion required\n")
                return response("install_then_complete_upgrade")
            if "--abandon-upgrade" in actual:
                self.assertEqual(actual, [*arguments, "--abandon-upgrade", operation_id, "--json"])
                self.assertEqual(_options["expected"], (1,))
                if fault == "abandon granted":
                    fence.unlink()
                    return {"supervisor_control": {"state": "upgrade_abandoned"}}
                return {"error": "refused", "supervisor_control": {"state": "blocked",
                        "reason_code": "upgrade_operation_mismatch", "upgrade": {"mode": "operation_required",
                         "operation_id": operation_id, "phase": "awaiting_installation"}}}
            if "--complete-upgrade" in actual:
                previous = [call for call in calls[:-1] if "--complete-upgrade" in call]
                if fault == "preflight pending" and not previous:
                    return {"supervisor_control": {"state": "blocked",
                            "next_action": "repeat_supervisor_ensure_owner"}}
                if completed:
                    if fault == "historical effect":
                        (journal / "unexpected-new-owner.json").write_text("new owner effect\n")
                    elif fault == "historical drain":
                        fence.write_text("unexpected new drain\n")
                    elif fault == "historical daemon":
                        historical_pid = 18003
                    return response("inspect_supervisor_status", complete=True)
                if fault == "preflight pending":
                    self.assertNotIn("--refresh-owner", actual)
                else:
                    self.assertIn("--refresh-owner", actual)
                completed = True
                fence.unlink()
                write_json(self.supervisor / "migration-history.json", {"fixture_completed_operation": operation_id})
                return response("retry_dispatch", complete=True)
            if fence.exists():
                if fault == "ensure authorizes":
                    fence.write_text("unrelated ensure authorized the installation\n")
                return response("install_then_complete_upgrade")
            return {"status": "owner_ready", "supervisor_control": {"state": "ready"}}

        with patch.object(upgrade_live, "run_json", side_effect=run_control), \
                patch.object(upgrade_live, "private_shutdown_evidence", side_effect=lambda _config: (
                    historical_pid if completed else 18001, None, None)), \
                patch.object(upgrade_live, "private_daemon_process_gone", return_value=True) as absent:
            if fault and fault != "preflight pending":
                reason = {"ensure authorizes": "ordinary ensure authorized or advanced",
                          "abandon granted": "unsafe abandonment",
                          "historical effect": "historical completion repeated",
                          "historical drain": "historical completion repeated",
                          "historical daemon": "historical completion replaced"}[fault]
                with self.assertRaisesRegex(RuntimeError, reason):
                    upgrade_live.prove_proactive_same_pair_upgrade(self.root / "delegate", {}, self.state, config,
                                                              self.root, capture_root=None)
                if fault in ("ensure authorizes", "abandon granted"):
                    self.assertFalse(any("--complete-upgrade" in call for call in calls))
                    absent.assert_not_called()
            else:
                evidence = upgrade_live.prove_proactive_same_pair_upgrade(self.root / "delegate", {}, self.state, config,
                                                                    self.root, capture_root=None)
                self.assertEqual(evidence["operation_id"], operation_id)
                self.assertTrue(evidence["fresh_daemon"])
                self.assertTrue(evidence["historical_repeat_no_effect"])
                self.assertTrue(evidence["granted_abandon_refused"])
                self.assertEqual(len(calls), 8 if fault == "preflight pending" else 6)
                self.assertEqual(absent.call_args.args[0], 18001)

    def test_proactive_same_pair_noop_installation_requires_completion_and_fresh_daemon(self):
        self._proactive_upgrade_case()

    def test_proactive_upgrade_detects_unrelated_ensure_authorization(self):
        self._proactive_upgrade_case("ensure authorizes")

    def test_proactive_upgrade_rejects_release_after_manual_installation_grant(self):
        self._proactive_upgrade_case("abandon granted")

    def test_proactive_upgrade_detects_historical_owner_effect(self):
        self._proactive_upgrade_case("historical effect")

    def test_proactive_upgrade_detects_historical_new_drain(self):
        self._proactive_upgrade_case("historical drain")

    def test_proactive_upgrade_detects_historical_daemon_replacement(self):
        self._proactive_upgrade_case("historical daemon")

    def test_proactive_upgrade_waits_for_preflight_without_repeating_owner_refresh(self):
        self._proactive_upgrade_case("preflight pending")


if __name__ == "__main__":
    unittest.main()
