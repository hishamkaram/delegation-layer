"""Upgrade controls preserve immutable proposals across installed retargets."""

import hashlib
import io
from pathlib import Path
import tempfile
import unittest
from types import SimpleNamespace
from unittest.mock import patch
from unittest.mock import Mock

from scripts.acceptance.evidence.encoding import canonical_go_json
from scripts.acceptance.evidence.files import read_json
from scripts.acceptance.evidence.files import write_json
from scripts.acceptance.evidence.files import write_bytes
from scripts.acceptance.private_cli import upgrade as upgrade
from scripts.acceptance.private_cli.tests.fixtures import materialize_candidate_pair
from scripts.acceptance.private_cli.tests.fixtures import materialize_supervisor_pair
from scripts.acceptance.processes.contracts import BoundedCommandError
from scripts.acceptance.processes.contracts import CommandFailure


class InstalledUpgradeRecordTests(unittest.TestCase):
    def setUp(self):
        temporary = tempfile.TemporaryDirectory(prefix="delegate-upgrade-records-")
        self.addCleanup(temporary.cleanup)
        self.root = Path(temporary.name)
        self.state = self.root / "state"
        self.supervisor = self.state / ".supervisor"
        self.libexec = self.root / "libexec"
        self.supervisor.mkdir(parents=True)
        self.libexec.mkdir()
        self.binding = {"executable_identity": "installed-path-v1", "observed_version": "4.0.4", "config_path": "/fixture/old-config.yml",
                        "config_digest": "a" * 64, "resolved_config_sha256": "d" * 64,
                        "endpoint": "unix:/fixture/a.sock"}
        for name, field in (("pueue", "client"), ("pueued", "daemon")):
            executable = self.libexec / name
            executable.write_text("original fixture program source\n")
            executable.chmod(0o700)
            self.binding[field + "_executable"] = str(executable)
        write_json(self.supervisor / "supervisor.identity.json", {"schema_version": 1, "binding": self.binding})
        write_json(self.supervisor / "daemon.identity.json", {
            "executable_identity": "installed-path-v1", "executable": str(self.libexec / "pueued")})
        for name in ("transition.lock", "bootstrap.lock"):
            (self.supervisor / name).touch()

    def record_bytes(self):
        return {name: (self.supervisor / name).read_bytes() for name in
                ("supervisor.identity.json", "daemon.identity.json")}

    def test_observation_preserves_both_records_without_opening_installed_programs(self):
        before = self.record_bytes()
        real_open = Path.open

        def open_record(path, *args, **kwargs):
            if path.parent == self.libexec:
                self.fail("installed program contents were opened")
            return real_open(path, *args, **kwargs)

        with patch.object(Path, "open", open_record):
            result = upgrade.observe_installed_package(self.state, self.libexec)
        self.assertEqual(result, self.binding)
        self.assertEqual(self.record_bytes(), before)

    def test_missing_or_wrong_installed_role_and_pending_transition_preserve_records(self):
        before = self.record_bytes()
        for name in ("pueue", "pueued"):
            executable = self.libexec / name
            executable.chmod(0o600)
            with self.subTest(role=name), self.assertRaisesRegex(RuntimeError, "unexpected installed supervisor"):
                upgrade.observe_installed_package(self.state, self.libexec)
            self.assertEqual(self.record_bytes(), before)
            executable.chmod(0o700)
        (self.supervisor / "migration.json").write_text("{}")
        with self.assertRaisesRegex(RuntimeError, "pending migration"):
            upgrade.observe_installed_package(self.state, self.libexec)
        self.assertEqual(self.record_bytes(), before)

    def test_no_fabricated_historical_or_mixed_executable_identity(self):
        path = self.supervisor / "supervisor.identity.json"
        for binding in ({key: value for key, value in self.binding.items() if key != "executable_identity"},
                        {**self.binding, "daemon_sha256": "historical-value"}):
            write_json(path, {"schema_version": 1, "binding": binding}, replace=True)
            before = self.record_bytes()
            with self.subTest(binding=binding), self.assertRaises(RuntimeError):
                upgrade.observe_installed_package(self.state, self.libexec)
            self.assertEqual(self.record_bytes(), before)

    def test_warm_queue_identity_requires_one_exact_running_receipt(self):
        task_id = "c" * 32
        directory = self.state / "tasks" / task_id
        directory.mkdir(parents=True)
        write_json(directory / "supervisor.ref.json", {
            "task_id": task_id, "label": "delegate-exact-task", "numeric_task_id": 7,
        })
        row = {"id": 7, "label": "delegate-exact-task", "status": {"Running": {}}}
        options = (self.state, {"task_id": task_id}, self.libexec / "pueue", self.root / "config", {}, None)
        with patch.object(upgrade, "pueue_snapshot", return_value={"tasks": {"7": row}}):
            upgrade._require_one_warm_queue_identity(*options)
        for rows in ({}, {"7": {**row, "id": 8}}, {"7": {**row, "status": {"Stashed": {}}}},
                     {"7": row, "8": {**row, "id": 8}}):
            with self.subTest(rows=rows), \
                    patch.object(upgrade, "pueue_snapshot", return_value={"tasks": rows}), \
                    self.assertRaisesRegex(RuntimeError, "exactly one matching running"):
                upgrade._require_one_warm_queue_identity(*options)

    def _warm_removal_case(self, fault=""):
        old_delegate = self.root / "old-delegate"
        old_delegate.write_text("owned fixture source\n")
        historical = self.state / "tasks" / ("d" * 32)
        historical.mkdir(parents=True)
        (historical / "outcome.json").write_text("committed fixture evidence\n")
        history = upgrade.snapshot(historical)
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

        with patch.object(upgrade, "run_json", side_effect=ensure), \
                patch.object(upgrade, "_upgrade_live_leases", return_value=[{"owned": "lease"}]), \
                patch.object(upgrade.LiveFIFOLeaseCohort, "acquire", side_effect=cohorts), \
                patch.object(upgrade, "private_shutdown_evidence", side_effect=daemon_evidence), \
                patch.object(upgrade, "private_daemon_process_gone", return_value=True) as predecessor_gone, \
                patch.object(upgrade, "pueue_snapshot", side_effect=queue):
            options = dict(brief=self.root / "brief", capture_root=None, client=client, collect=collect,
                           config=self.root / "config", delegate=self.root / "candidate", dispatch=dispatch,
                           env={}, gate=gate, historical_directory=historical, history=history,
                           lease_nonce="c" * 32, old_delegate=old_delegate, old_libexec=self.libexec,
                           receipts=self.root, remove_old_package=remove_old, state=self.state,
                           waiter_directory=self.root / "waiters")
            if fault:
                reason = {"not ready": "omitted supervisor control", "provenance": "changed daemon provenance",
                          "operation": "replaced its operation", "premature completion": "did not block",
                          "daemon replaced": "replaced the original daemon",
                          "drain replaced": "replaced the original daemon"}[fault]
                with self.assertRaisesRegex(RuntimeError, reason):
                    upgrade.prove_live_package_removal(**options)
                self.assertTrue(gate.exists(), "unproven task closure removed its release gate")
                collect.assert_not_called()
            else:
                evidence = upgrade.prove_live_package_removal(**options)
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
                self.assertEqual(upgrade.snapshot(historical), history)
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

        with patch.object(upgrade, "run_json", side_effect=run_control), \
                patch.object(upgrade, "private_shutdown_evidence", side_effect=lambda _config: (
                    historical_pid if completed else 18001, None, None)), \
                patch.object(upgrade, "private_daemon_process_gone", return_value=True) as absent:
            if fault and fault != "preflight pending":
                reason = {"ensure authorizes": "ordinary ensure authorized or advanced",
                          "historical effect": "historical completion repeated",
                          "historical drain": "historical completion repeated",
                          "historical daemon": "historical completion replaced"}[fault]
                with self.assertRaisesRegex(RuntimeError, reason):
                    upgrade.prove_proactive_same_pair_upgrade(self.root / "delegate", {}, self.state, config,
                                                              self.root, capture_root=None)
                if fault == "ensure authorizes":
                    self.assertFalse(any("--complete-upgrade" in call for call in calls))
                    absent.assert_not_called()
            else:
                evidence = upgrade.prove_proactive_same_pair_upgrade(self.root / "delegate", {}, self.state, config,
                                                                    self.root, capture_root=None)
                self.assertEqual(evidence["operation_id"], operation_id)
                self.assertTrue(evidence["fresh_daemon"])
                self.assertTrue(evidence["historical_repeat_no_effect"])
                self.assertEqual(len(calls), 7 if fault == "preflight pending" else 5)
                self.assertEqual(absent.call_args.args[0], 18001)

    def test_proactive_same_pair_noop_installation_requires_completion_and_fresh_daemon(self):
        self._proactive_upgrade_case()

    def test_proactive_upgrade_detects_unrelated_ensure_authorization(self):
        self._proactive_upgrade_case("ensure authorizes")

    def test_proactive_upgrade_detects_historical_owner_effect(self):
        self._proactive_upgrade_case("historical effect")

    def test_proactive_upgrade_detects_historical_new_drain(self):
        self._proactive_upgrade_case("historical drain")

    def test_proactive_upgrade_detects_historical_daemon_replacement(self):
        self._proactive_upgrade_case("historical daemon")

    def test_proactive_upgrade_waits_for_preflight_without_repeating_owner_refresh(self):
        self._proactive_upgrade_case("preflight pending")

    def pending(self, *, binding=None, shutdown=False, proposal_digest=None, source=None, group_directory=None,
                legacy_pid=0, legacy_process_start=""):
        source = self.binding if source is None else source
        group_directory = self.state / "inspection-group" if group_directory is None else group_directory
        group_directory.mkdir(exist_ok=True)
        root_id = "a" * 32
        legacy = {"schema_version": 1, "root_id": root_id, "supervisor": source,
                  "name": "delegation-inspection-" + root_id, "parallel_tasks": 1}
        successor = {"schema_version": 1, "root_id": root_id, "supervisor": binding or self.binding,
                     "name": "delegation-inspection-" + root_id, "parallel_tasks": 1}
        group = {"schema_version": 1, "root_id": root_id,
                 "legacy_sha256": hashlib.sha256(canonical_go_json(legacy)).hexdigest(),
                 "successor_sha256": proposal_digest or hashlib.sha256(canonical_go_json(successor)).hexdigest(),
                 "successor": successor}
        write_bytes(group_directory / "request.json", canonical_go_json(legacy), replace=True)
        write_bytes(group_directory / "migration.json", canonical_go_json(group), replace=True)
        write_json(self.supervisor / "migration.json", {
            "legacy": {name: source[name] for name in
                       ("config_path", "config_digest", "resolved_config_sha256", "endpoint")},
            "legacy_shutdown_requested": shutdown, "legacy_pid": legacy_pid,
            "legacy_process_start": legacy_process_start,
            "successor": {"executable": (binding or self.binding)["daemon_executable"]},
        }, replace=True)
        return group_directory / "migration.json", self.supervisor / "migration.json"

    def generation_history(self):
        active = {**self.binding, "config_path": "/fixture/config<&>.yml", "config_digest": "b" * 64,
                  "resolved_config_sha256": "c" * 64, "endpoint": "unix:/fixture/b.sock"}
        group_path, _private = self.pending(binding=active)
        write_bytes(group_path.parent / "migration-complete.json", group_path.read_bytes(), replace=True)
        write_json(self.supervisor / "supervisor.identity.json", {"schema_version": 1, "binding": active}, replace=True)
        # Independently authored Go struct bytes: exact field order, HTML escapes,
        # and trailing newline from GroupGeneration + task.MarshalCanonical.
        expected = (b'{"config_path":"/fixture/config\\u003c\\u0026\\u003e.yml","config_digest":"' + b'b' * 64
                    + b'","resolved_config_sha256":"' + b'c' * 64 + b'","endpoint":"unix:/fixture/b.sock"}\n')
        directory = self.state / ("inspection-group-" + hashlib.sha256(expected).hexdigest()[:16])
        return active, directory

    def successive_pending(self):
        active, directory = self.generation_history()
        pending = self.root / "pending-libexec"
        pending.mkdir(exist_ok=True)
        target = {**active, "config_digest": "e" * 64, "resolved_config_sha256": "f" * 64,
                  "endpoint": "unix:/fixture/c.sock"}
        for name, field in (("pueue", "client"), ("pueued", "daemon")):
            program = pending / name
            program.write_text("original finite fixture program source\n")
            program.chmod(0o700)
            target[field + "_executable"] = str(program)
        paths = self.pending(binding=target, source=active, group_directory=directory)
        return pending, active, directory, paths

    def test_successive_pending_selects_current_generation_instead_of_completed_root_history(self):
        pending, active, directory, paths = self.successive_pending()
        self.assertEqual(read_json(self.state / "inspection-group/request.json")["supervisor"], self.binding)
        request = read_json(directory / "request.json")
        self.assertEqual(request["supervisor"], active)
        self.assertEqual(tuple(request), ("schema_version", "root_id", "supervisor", "name", "parallel_tasks"))
        self.assertEqual(tuple(read_json(paths[0])),
                         ("schema_version", "root_id", "legacy_sha256", "successor_sha256", "successor"))
        protected = (*paths, self.state / "inspection-group/migration.json",
                     self.state / "inspection-group/migration-complete.json")
        before = {path: path.read_bytes() for path in protected}
        upgrade.require_pending_successor(pending, self.state, self.supervisor)
        self.assertEqual({path: path.read_bytes() for path in protected}, before)

    def test_successive_pending_rejects_missing_source_request_journal_and_invalid_proposal(self):
        for fault in ("missing source", "empty coordinate", "wrong coordinate type", "missing root request",
                      "missing generation request", "wrong generation request", "invalid root request", "missing generation journal",
                      "proposal digest", "wrong installed role", "missing installed role", "wrong private target"):
            with self.subTest(fault=fault):
                pending, _active, directory, paths = self.successive_pending()
                if fault in ("missing source", "empty coordinate", "wrong coordinate type"):
                    record = read_json(paths[1])
                    if fault == "missing source":
                        record.pop("legacy")
                    else:
                        record["legacy"]["endpoint"] = "" if fault == "empty coordinate" else 7
                    write_json(paths[1], record, replace=True)
                elif fault in ("missing root request", "missing generation request", "missing generation journal"):
                    path = {"missing root request": self.state / "inspection-group/request.json",
                            "missing generation request": directory / "request.json",
                            "missing generation journal": directory / "migration.json"}[fault]
                    path.unlink()
                elif fault == "wrong generation request":
                    write_json(directory / "request.json", {"supervisor": self.binding}, replace=True)
                elif fault == "invalid root request":
                    write_json(self.state / "inspection-group/request.json", {"supervisor": {"endpoint": "unix:/bad"}}, replace=True)
                elif fault == "wrong private target":
                    private = read_json(paths[1])
                    private["successor"]["executable"] = str(self.libexec / "pueued")
                    write_json(paths[1], private, replace=True)
                elif fault == "missing installed role":
                    (pending / "pueue").unlink()
                else:
                    proposal = read_json(paths[0])
                    if fault == "proposal digest":
                        proposal["successor_sha256"] = "0" * 64
                    else:
                        proposal["successor"]["supervisor"]["client_executable"] = str(self.libexec / "pueue")
                        proposal["successor_sha256"] = hashlib.sha256(canonical_go_json(proposal["successor"])).hexdigest()
                    write_bytes(paths[0], canonical_go_json(proposal), replace=True)
                before = {path: path.read_bytes() for path in (*paths, directory / "request.json") if path.exists()}
                with self.assertRaises((RuntimeError, FileNotFoundError)):
                    upgrade.require_pending_successor(pending, self.state, self.supervisor)
                self.assertEqual({path: path.read_bytes() for path in before}, before)


    def test_pending_proposal_is_validated_without_rewriting_identity_or_sealed_evidence(self):
        paths = self.pending()
        before = {path: path.read_bytes() for path in paths}
        upgrade.require_pending_successor(self.libexec, self.state, self.supervisor)
        self.assertEqual({path: path.read_bytes() for path in paths}, before)
        self.assertEqual(read_json(paths[0])["successor"]["supervisor"], self.binding)

    def test_pending_proposal_rejects_foreign_role_digest_drift_and_shutdown_progress(self):
        invalid = (
            {"binding": {**self.binding, "client_executable": str(self.root / "pueue")}},
            {"binding": {**self.binding, "daemon_sha256": "historical-value"}},
            {"proposal_digest": "0" * 64}, {"shutdown": True},
            {"legacy_pid": 1}, {"legacy_process_start": "recorded-process"},
        )
        for options in invalid:
            with self.subTest(options=options):
                paths = self.pending(**options)
                before = {path: path.read_bytes() for path in paths}
                with self.assertRaises(RuntimeError):
                    upgrade.require_pending_successor(self.libexec, self.state, self.supervisor)
                self.assertEqual({path: path.read_bytes() for path in paths}, before)

    def run_reversible_retarget(self, *, fault=None, generation=False, wrong_source=False):
        active, group_directory = self.generation_history() if generation else (self.binding, self.state / "inspection-group")
        history = {path: path.read_bytes() for path in (self.state / "inspection-group/migration.json",
                   self.state / "inspection-group/migration-complete.json")} if generation else {}
        config = self.supervisor / "pueue.yml"
        config.write_text("fixture configuration\n")
        handle = io.BytesIO(b"fixture configuration\n")
        self.addCleanup(handle.close)
        predecessor = SimpleNamespace(backup_content=handle.getvalue(), backup_handle=handle)
        cleanups = []
        observed = {}
        current = {**active, "config_path": str(config), "config_digest": "e" * 64,
                   "resolved_config_sha256": "f" * 64, "endpoint": "unix:" + str(config.parent / "run/upgrade.sock")}

        def interrupt(*, delegate, package_owner, pending_libexec, **_options):
            self.assertEqual(delegate, self.root / "pending-package/install/delegate")
            self.assertTrue(delegate.is_file() and (pending_libexec / "pueued").is_file())
            observed["selected"] = delegate
            self.pending(binding={**current, "client_executable": str(pending_libexec / "pueue"),
                                  "daemon_executable": str(pending_libexec / "pueued")},
                         source=active, group_directory=group_directory)
            if wrong_source:
                path = self.supervisor / "migration.json"
                private = read_json(path)
                private["legacy"] = {name: self.binding[name] for name in
                                     ("config_path", "config_digest", "resolved_config_sha256", "endpoint")}
                write_json(path, private, replace=True)
            package_owner.rollback()
            return "/unused/socket"

        def retry(_delegate, _environment, _arguments, **options):
            self.assertFalse(observed["selected"].exists())
            observed["retry_options"] = options
            if fault == "nonzero":
                raise RuntimeError("delegate command failed")
            selected = {**current}
            if fault == "wrong pair":
                selected["daemon_executable"] = str(self.root / "other/pueued")
            if fault == "endpoint":
                selected["endpoint"] = "unix:/wrong.sock"
            write_json(self.supervisor / "supervisor.identity.json", {"schema_version": 1, "binding": selected}, replace=True)
            write_json(self.supervisor / "daemon.identity.json",
                       {"executable_identity": "installed-path-v1", "executable": selected["daemon_executable"]}, replace=True)
            primary = read_json(group_directory / "migration.json")
            successor = {"schema_version": 1, "root_id": "a" * 32, "supervisor": selected,
                         "name": "delegation-inspection-" + "a" * 32, "parallel_tasks": 1}
            completion = {"schema_version": 1, "root_id": "a" * 32, "legacy_sha256": primary["legacy_sha256"],
                          "successor_sha256": hashlib.sha256(canonical_go_json(successor)).hexdigest(),
                          "successor": successor}
            alternate = group_directory / ("migration-" + completion["successor_sha256"][:32] + ".json")
            write_bytes(alternate, canonical_go_json(completion), replace=True)
            if fault == "completion digest":
                completion["successor_sha256"] = "0" * 64
            elif fault == "completion binding":
                completion = {**completion, "successor": {**successor, "supervisor": active}}
            elif fault == "completion source":
                completion["legacy_sha256"] = "0" * 64
            write_bytes(group_directory / "migration-complete.json", canonical_go_json(completion), replace=True)
            if fault == "alternate":
                write_bytes(alternate, canonical_go_json({**completion, "legacy_sha256": "0" * 64}), replace=True)
            if fault != "private pending":
                (self.supervisor / "migration.json").unlink()
            if fault == "proposal":
                (group_directory / "migration.json").write_text("changed original C proposal\n")
            elif fault == "root history":
                (self.state / "inspection-group/migration-complete.json").write_text("changed root history\n")
            control = {"state": "migrated", "next_action": "retry_dispatch"}
            if fault == "blocked":
                control["state"] = "blocked"
            elif fault == "wrong action":
                control["next_action"] = "stop_and_report"
            return {"supervisor_control": control}

        rows = {"7": {"id": 7, "label": "original ended row", "status": {"Done": {"result": "Success"}}}}
        snapshots = [{"tasks": rows}, {"tasks": {**rows, "8": {"id": 8}} if fault == "queue" else rows}]
        with patch.object(upgrade, "install_package_layout", wraps=upgrade.install_package_layout) as install, \
                patch("scripts.acceptance.private_cli.installation.build_candidate_pair",
                      side_effect=materialize_candidate_pair), \
                patch.object(upgrade, "install_supervisor_pair", side_effect=materialize_supervisor_pair), \
                patch.object(upgrade, "capture_predecessor_shutdown_target", return_value=predecessor), \
                patch.object(upgrade, "interrupt_pending_migration", side_effect=interrupt), \
                patch.object(upgrade, "run_json", side_effect=retry), \
                patch.object(upgrade, "pueue_snapshot", side_effect=snapshots), \
                patch.object(upgrade, "await_pending_predecessor") as awaited:
            options = dict(delegate=self.root / "current/delegate", client=self.libexec / "pueue",
                           real_client=self.libexec / "pueue", state=self.state, config=config, env={},
                           receipts=self.root, supervisor_cleanups=cleanups, attempted_task_ids=[], capture_root=None,
                           fixture_base=self.root, source_root=Path("/explicit/source"))
            if fault or wrong_source:
                expected = {
                    "proposal": "rewrote immutable inspection", "root history": "rewrote immutable inspection",
                    "private pending": "pending migration.json", "wrong pair": "supervisor selection is unavailable",
                    "endpoint": "upgrade endpoint", "queue": "queue rows", "nonzero": "delegate command failed",
                    "blocked": "did not complete reversible", "wrong action": "did not complete reversible",
                }.get(fault, "source disagrees" if wrong_source else "retarget completion")
                with self.assertRaisesRegex(RuntimeError, expected):
                    upgrade.run_pending_package_upgrade(**options)
                awaited.assert_not_called()
                self.assertFalse(handle.closed)
                self.assertEqual(len(cleanups), 1)
            else:
                evidence = upgrade.run_pending_package_upgrade(**options)
                self.assertTrue(evidence["reversible_retarget_completed"])
                self.assertTrue(evidence["inspection_proposals_preserved"])
                self.assertTrue(evidence["queue_rows_preserved"])
                self.assertEqual(evidence["active_binding"], current)
                self.assertEqual(observed["retry_options"]["expected"], (0,))
                self.assertEqual(cleanups, [])
                self.assertTrue(handle.closed)
                awaited.assert_called_once_with(None, predecessor)
            self.assertEqual(install.call_args.args[1:],
                             (Path("/explicit/source"), self.root / "pending-package", False))
        self.assertFalse((self.root / "pending-package").exists())
        if fault != "root history":
            self.assertEqual({path: path.read_bytes() for path in history}, history)

    def test_removed_pre_shutdown_successor_retargets_and_closes_predecessor_handle(self):
        self.run_reversible_retarget()

    def test_unconsumed_private_journal_retains_predecessor_cleanup_obligation(self):
        self.run_reversible_retarget(fault="private pending")

    def test_retarget_preserves_current_source_proposal_and_completed_root_history(self):
        self.run_reversible_retarget(generation=True)

    def test_retarget_rejects_immutable_proposal_and_root_history_rewrite(self):
        for fault in ("proposal", "root history"):
            with self.subTest(fault=fault):
                self.run_reversible_retarget(generation=True, fault=fault)

    def test_retarget_rejects_invalid_completion_pair_queue_and_public_result(self):
        for fault in ("completion digest", "completion binding", "completion source", "alternate",
                      "wrong pair", "endpoint", "queue", "blocked", "wrong action", "nonzero"):
            with self.subTest(fault=fault):
                self.run_reversible_retarget(generation=True, fault=fault)

    def test_retarget_rejects_private_source_disagreement(self):
        self.run_reversible_retarget(generation=True, wrong_source=True)

    def test_unproven_build_child_closure_retains_the_pending_installation_namespace(self):
        token = None

        def fail_stage(*, package_owner, base, **_options):
            nonlocal token
            token = package_owner.create("pending package", base / "pending-package", base)
            raise RuntimeError("candidate installation failed") from BoundedCommandError(CommandFailure.TERMINATION_TIMEOUT)

        with patch.object(upgrade, "stage_pending_package", side_effect=fail_stage):
            with self.assertRaisesRegex(RuntimeError, "candidate installation failed") as error:
                upgrade.run_pending_package_upgrade(
                    delegate=self.root / "current/delegate", client=self.libexec / "pueue",
                    real_client=self.libexec / "pueue", state=self.state, config=self.supervisor / "pueue.yml",
                    env={}, receipts=self.root, supervisor_cleanups=[], attempted_task_ids=[], capture_root=None,
                    fixture_base=self.root, source_root=Path("/explicit/source"),
                )
        self.assertTrue((self.root / "pending-package").is_dir())
        if token is None:
            self.fail("the failed stage did not register its owned pending package")
        self.assertTrue(token.consumed)
        self.assertTrue(any(str(self.root / "pending-package") in note for note in error.exception.__notes__))


class ClosureMemoHistoryTests(unittest.TestCase):
    """Each closure memo version is derived, write-once acceleration, never history."""

    def setUp(self):
        temporary = tempfile.TemporaryDirectory(prefix="delegate-closure-memo-")
        self.addCleanup(temporary.cleanup)
        self.task = Path(temporary.name) / ("b" * 32)
        (self.task / "lifetime").mkdir(parents=True)
        write_json(self.task / "lifetime" / "terminated.json", {"cause": "completed"})

    def _memo(self, version: int) -> None:
        reference = self.task / "lifetime" / "terminated.json"
        write_json(self.task / "lifetime" / f"closure-verified.v{version}.json", {
            "schema_version": version, "task_id": self.task.name,
            "reference": "lifetime/terminated.json",
            "reference_sha256": hashlib.sha256(reference.read_bytes()).hexdigest(),
            "records": [], "absent": [],
        })

    def test_upgrade_may_add_its_memo_beside_an_earlier_version(self):
        self._memo(1)
        history = upgrade.snapshot(self.task)
        self._memo(2)

        upgrade.require_committed_history(self.task, history, "history")

    def test_earlier_memo_must_not_be_rewritten(self):
        self._memo(1)
        history = upgrade.snapshot(self.task)
        memo = self.task / "lifetime" / "closure-verified.v1.json"
        record = read_json(memo)
        record["records"] = [{"name": "lifetime/terminated.json", "sha256": record["reference_sha256"]}]
        write_json(memo, record, replace=True)

        with self.assertRaisesRegex(RuntimeError, "closure memo rewritten"):
            upgrade.require_committed_history(self.task, history, "history")

    def test_memo_schema_must_match_its_name(self):
        for schema_version in (1, 2.0):
            with self.subTest(schema_version=schema_version):
                history = upgrade.snapshot(self.task)
                self._memo(2)
                memo = self.task / "lifetime" / "closure-verified.v2.json"
                record = read_json(memo)
                record["schema_version"] = schema_version
                write_json(memo, record, replace=True)

                with self.assertRaisesRegex(RuntimeError, "names another task or version"):
                    upgrade.require_committed_history(self.task, history, "history")
                memo.unlink()


if __name__ == "__main__":
    unittest.main()
