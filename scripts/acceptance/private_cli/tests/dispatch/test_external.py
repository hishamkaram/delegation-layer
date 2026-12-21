"""External handoff supervisor launch, case routing and final receipts."""

from contextlib import ExitStack, redirect_stdout
import io
import json
from pathlib import Path
import sys
import tempfile
from unittest.mock import patch
import pathlib
from scripts.acceptance.directories import operations as directories_operations
from scripts.acceptance.private_cli import configuration as private_cli_configuration
from scripts.acceptance.supervisor import config_policy as supervisor_config_policy
from scripts.acceptance.private_cli import application as application_impl
from scripts.acceptance.private_cli import finalization as finalization_impl
from scripts.acceptance.private_cli import scenario_entry as scenario_entry_impl
from scripts.acceptance.private_cli.handoff import cleanup as handoff_cleanup_impl
from scripts.acceptance.processes import operations as process_owner_impl
from scripts.acceptance.testing.resources import DirectoryPinOwner
from scripts.acceptance.private_cli.tests.dispatch.fixture import DispatchCase


class ExternalHandoffTests(DispatchCase):
    def test_external_supervisor_start_has_configured_parent_directories(self):
        owner = directories_operations.DirectoryOwner()
        started = []
        self.addCleanup(owner.rollback)

        for case_label in ("explicit-migrate", "automatic-models", "automatic-dispatch"):
            with self.subTest(case=case_label):
                case_root = owner.create(
                    "external handoff case " + case_label,
                    self.root / ("case-" + case_label), self.root,
                )
                external_root = owner.create(
                    "external supervisor " + case_label,
                    case_root.directory / "external-supervisor", case_root.directory,
                )
                handoff_cleanup_impl.prepare_external_supervisor_directories(
                    owner, external_root, case_label,
                )
                config = supervisor_config_policy.config_for(external_root.directory)
                configured = config["shared"]
                required_directories = tuple(
                    Path(configured[name])
                    for name in ("pueue_directory", "runtime_directory")
                )

                process_root = owner.create(
                    "external supervisor process capture " + case_label,
                    case_root.directory / "external-supervisor-processes", case_root.directory,
                )
                processes = process_owner_impl.Processes(
                    process_root.directory, environment={}, capture_root=process_root,
                    return_result=True,
                )
                test_case = self

                class FakePopen:
                    def __init__(self, argv, **_kwargs):
                        self.pid = 8000 + len(started)
                        self.returncode = 0
                        self.asserted_argv = tuple(argv)
                        test_case.assertTrue(all(path.is_dir() for path in required_directories))
                        started.append(case_label)

                    @staticmethod
                    def poll():
                        return 0

                    @staticmethod
                    def wait():
                        return 0

                with patch.object(process_owner_impl.subprocess, "Popen", FakePopen):
                    process = processes.start(
                        "external-daemon",
                        [str(self.sources["pueued"]), "-c",
                         str(external_root.directory / "pueue.yml")],
                        external_root.directory,
                    )
                    result = process.wait(timeout=1, expected=0)
                self.assertEqual(result["exit_code"], 0)

        self.assertEqual(started, [
            "explicit-migrate", "automatic-models", "automatic-dispatch",
        ])

    def test_external_handoff_success_writes_pass_receipt(self):
        receipt, error = self.execute_external_handoff_scenario()
        self.assertIsNone(error)
        self.assertEqual(receipt["result"], "PASS")
        self.assertEqual(receipt["status"], "passed")
        self.assertEqual(receipt["scenario"], private_cli_configuration.EXTERNAL_INSPECTION_HANDOFF_SCENARIO)
        cases = receipt["external_inspection_handoff"]
        self.assertEqual(set(cases), {
            "explicit-migrate", "automatic-models", "automatic-dispatch",
        })
        for label, case in cases.items():
            self.assertEqual(case["case"], label)
            self.assertEqual(case["handoff_action"], label)
            self.assertEqual(case["cleanup"], {
                "fixture_waiter_entries": "pending",
                "lifetime_closure": "canonical-managed-validator",
                "external_daemon": "pending",
                "private_daemon": "pending",
            })
        self.assertEqual(receipt["external_inspection_handoff_case_count"], 3)

    def test_external_handoff_closure_failure_writes_fail_receipt(self):
        receipt, error = self.execute_external_handoff_scenario(
            failure=RuntimeError("managed lifetime closure failed"),
        )
        self.assertIsInstance(error, RuntimeError)
        self.assertEqual(receipt["result"], "FAIL")
        self.assertEqual(receipt["status"], "failed")
        self.assertEqual(receipt["failure"]["phase"], "external_inspection_explicit_migrate")
        self.assertEqual(receipt["cleanup"]["private_root"]["status"], "retained")

    def execute_external_handoff_scenario(self, failure=None, failure_case=None,
                                          return_cleanup=False):
        base = Path(tempfile.mkdtemp(prefix=".dl-external-handoff-", dir=self.root)).resolve(strict=True)
        output_name = "failure" if failure else "success"
        if failure_case is not None:
            output_name += "-" + failure_case
        output = self.root / ("external-handoff-%s.json" % output_name)
        owners = []
        closure_calls = []
        shutdown_calls = []
        def tracked_owner():
            owner = DirectoryPinOwner(self)
            owners.append(owner)
            return owner

        run_handoff = _external_handoff_callback(failure, failure_case)
        def remove_root(_root_token, entries, **_kwargs):
            directories_operations.rollback_owned_directories(entries)

        def record_closure(state, task_ids, **_kwargs):
            closure_calls.append((state, tuple(task_ids)))
            return {}

        def record_shutdown(_delegate, client, config, _env, *, state, task_ids, **_kwargs):
            shutdown_calls.append((client, config, state, tuple(task_ids)))

        arguments = self.arguments(
            2, 2, output, scenario=private_cli_configuration.EXTERNAL_INSPECTION_HANDOFF_SCENARIO,
        )
        with ExitStack() as stack:
            stack.enter_context(patch.object(sys, "argv", arguments))
            stack.enter_context(patch.object(tempfile, "mkdtemp",
                                             return_value=str(base)))
            stack.enter_context(patch.object(pathlib.Path, "home",
                                             return_value=self.root))
            stack.enter_context(patch.object(application_impl, "DirectoryOwner",
                                             side_effect=tracked_owner))
            stack.enter_context(patch.object(
                scenario_entry_impl, "run_external_inspection_handoff_acceptance",
                side_effect=run_handoff, autospec=True,
            ))
            stack.enter_context(patch.object(
                finalization_impl, "remove_private_acceptance_root", side_effect=remove_root,
            ))
            stack.enter_context(patch.object(
                finalization_impl, "await_managed_lifetime_closure_until", side_effect=record_closure,
            ))
            stack.enter_context(patch.object(
                finalization_impl, "shutdown_terminal_private_supervisor", side_effect=record_shutdown,
            ))
            stack.enter_context(redirect_stdout(io.StringIO()))
            error = None
            try:
                application_impl.main()
            except RuntimeError as raised:
                error = raised
            finally:
                for owner in reversed(owners):
                    if not getattr(owner, "_transferred", False):
                        owner.release()
        result = (json.loads(output.read_text()), error)
        if return_cleanup:
            return (*result, closure_calls, shutdown_calls)
        return result

    def test_later_case_failure_binds_cleanup_to_each_current_case(self):
        for failure_case in ("automatic-models", "automatic-dispatch"):
            with self.subTest(failure_case=failure_case):
                receipt, error, closure_calls, shutdown_calls = self.execute_external_handoff_scenario(
                    failure=RuntimeError("case failed"), failure_case=failure_case,
                    return_cleanup=True,
                )
                self.assertIsInstance(error, RuntimeError)
                self.assertEqual(receipt["result"], "FAIL")
                self.assertEqual(len(closure_calls), 1)
                self.assertEqual(len(shutdown_calls), 1)
                closure_state, closure_task_ids = closure_calls[0]
                shutdown_client, shutdown_config, shutdown_state, shutdown_task_ids = shutdown_calls[0]
                self.assertEqual(closure_state, shutdown_state)
                self.assertEqual(closure_task_ids, shutdown_task_ids)
                self.assertEqual(closure_state.name, "state")
                self.assertEqual(closure_state.parent.name, "external-handoff-" + failure_case)
                self.assertEqual(closure_task_ids, (
                    failure_case + "-task-a", failure_case + "-task-b",
                ))
                self.assertEqual(shutdown_config, closure_state / ".supervisor" / "pueue.yml")
                self.assertEqual(shutdown_client.name, "pueue")


def _external_handoff_callback(failure, failure_case):
    def run_handoff(*, private_config, attempted_task_ids, case_label, handoff_action, **_kwargs):
        private_config.parent.mkdir(parents=True, exist_ok=True)
        private_config.write_text("fixture private config\n")
        attempted_task_ids.extend([case_label + "-task-a", case_label + "-task-b"])
        if failure is not None and (failure_case is None or case_label == failure_case):
            raise failure
        return {
            "scenario": private_cli_configuration.EXTERNAL_INSPECTION_HANDOFF_SCENARIO,
            "case": case_label,
            "handoff_action": handoff_action,
            "cleanup": {
                "fixture_waiter_entries": "pending",
                "lifetime_closure": "canonical-managed-validator",
                "external_daemon": "pending",
                "private_daemon": "pending",
            },
        }
    return run_handoff
