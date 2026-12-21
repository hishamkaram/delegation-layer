"""Populate native aggregate and case receipts for an exact archive."""

import json

from scripts.release_verification import installation
import scripts.acceptance.native_evidence.aggregate as native_evidence_aggregate
import scripts.acceptance.native_evidence.contract as native_evidence_contract
import scripts.acceptance.native_evidence.directories as native_evidence_directories
from scripts.acceptance.native.tests.support import lifetime_closure_source
from scripts.acceptance.native.tests.support import production_acp_source
from scripts.release_tests.archive.fixture import ArchiveCase, TAG, REVISION


class NativeCase(ArchiveCase):
    def write_passing_aggregate_case(self, index, case, case_directory, *, installed_paths=None):
        aliases = native_evidence_contract._expected_task_aliases(case.provider, case.scenario)
        session = "session-" + case.case_id
        tasks = {
            alias: f"{index + 1:016x}{position + 1:016x}"
            for position, alias in enumerate(aliases)
        }
        provider_executable = str((self.root / "provider-runtime").resolve())
        provider_runtimes = {
            task_id: {
                "executable": provider_executable,
                "version": f"fixture-{position + 1}",
            }
            for position, (alias, task_id) in enumerate(tasks.items())
        }
        first_task_id = tasks[aliases[0]]
        first_runtime = provider_runtimes[first_task_id]
        (case_directory / "success.json").write_text(json.dumps({
            "gate": "acceptance-native", "status": "passed", "provider": case.provider,
            "mode": case.permission, "scenario": case.scenario,
            "requested_model": None, "requested_effort": None,
            "tasks": tasks,
            "provider_sessions": {alias: session for alias in aliases},
            "provider_versions": {
                alias: provider_runtimes[task_id]["version"]
                for alias, task_id in tasks.items()
            },
            "provider_runtime_identities": provider_runtimes,
            "natural_daemon_shutdown": True,
            "lifetime_closure": lifetime_closure_source(tasks),
            **({"production_acp": production_acp_source(
                tasks, {alias: session for alias in aliases})}
               if case.provider == "opencode:run" else {}),
        }), encoding="utf-8")
        (case_directory / "binding.json").write_text(json.dumps({
            "provider": case.provider, "mode": case.permission,
            "scenario": case.scenario,
            "provider_identity_scope": "first-admitted-task",
            "provider_task_id": first_task_id,
            "requested_model": None, "requested_effort": None,
            "provider_executable": first_runtime["executable"],
            "provider_version": first_runtime["version"],
            "schema_version": 2, "representation": "installed-paths",
            "installed_executables": installed_paths or {
                name: str((self.extract / name).resolve()) for name in installation.BINARIES},
        }), encoding="utf-8")
        (case_directory / "cleanup.json").write_text(json.dumps({
            "status": "removed", "supervisor_shutdown_observed": True,
            "raw_process_captures": "removed",
        }), encoding="utf-8")

    def write_aggregate(self, *, source_revision=REVISION, status="PASS", require_pass=False,
                        first_case_paths=None):
        root = self.root / "native-aggregate-fixture"
        (root / native_evidence_contract.CASE_ROOT_NAME).mkdir(parents=True)
        (root / native_evidence_contract.COMPACT_RECEIPT_ROOT_NAME).mkdir()
        matrix = [native_evidence_contract.MATRIX_HEADER]
        for index, case in enumerate(native_evidence_contract.EXPECTED_CASES):
            case_directory = native_evidence_directories.prepare_case_directory(root, case.case_id)
            if status == "PASS" or (status == "FAIL" and index):
                self.write_passing_aggregate_case(
                    index, case, case_directory,
                    installed_paths=first_case_paths if index == 0 else None)
                matrix.append("\t".join((case.case_id, case.provider, case.permission,
                                         case.scenario, "0", "PASS", case.case_output)) + "\n")
            elif status == "BLOCKED":
                (case_directory / "failure.json").write_text(json.dumps({
                    "gate": "acceptance-native", "status": "BLOCKED", "provider": case.provider,
                    "scenario": case.scenario, "requested_model": None,
                    "requested_effort": None,
                }), encoding="utf-8")
                matrix.append("\t".join((case.case_id, case.provider, case.permission,
                                         case.scenario, "2", "BLOCKED", case.case_output)) + "\n")
            else:
                (case_directory / "failure.json").write_text(json.dumps({
                    "gate": "acceptance-native", "status": "failed", "provider": case.provider,
                    "scenario": case.scenario,
                }), encoding="utf-8")
                (case_directory / "raw-provider-output").write_text(
                    f"simulated-provider-output-{case.case_id}", encoding="utf-8")
                matrix.append("\t".join((case.case_id, case.provider, case.permission,
                                         case.scenario, "1", "FAIL", case.case_output)) + "\n")
        matrix_path = root / native_evidence_contract.CASE_MATRIX_NAME
        matrix_path.write_text("".join(matrix), encoding="ascii")
        result, _ = native_evidence_aggregate.build_aggregate(
            root, matrix_path, root / native_evidence_contract.AGGREGATE_RECEIPT_NAME,
            tag=TAG, source_revision=source_revision, require_pass=require_pass,
        )
        self.assertEqual(result["status"], status)
        return root / native_evidence_contract.AGGREGATE_RECEIPT_NAME
