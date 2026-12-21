"""Produce a finite native matrix with real case identities and compact receipts."""

from __future__ import annotations

import json
from pathlib import Path
import tempfile
import unittest

import scripts.acceptance.native_evidence.aggregate as native_evidence_aggregate
import scripts.acceptance.native_evidence.directories as native_evidence_directories
from scripts.acceptance.native.tests.support import lifetime_closure_source
from scripts.acceptance.native.tests.support import production_acp_source
from scripts.acceptance.native_evidence import contract as evidence_contract


class MatrixFixture:
    def __init__(self, root: Path):
        self.root = root

    def write_pass_case(self, index, case, case_directory, requested_model, requested_effort):
        aliases = evidence_contract._expected_task_aliases(case.provider, case.scenario)
        session = "session-" + case.case_id
        tasks = {
            alias: f"{index + 1:016x}{position + 1:016x}"
            for position, alias in enumerate(aliases)
        }
        provider_runtimes = {
            task_id: {
                "executable": f"/fixture/provider-{position + 1}",
                "version": f"1.{position}",
            }
            for position, task_id in enumerate(tasks.values())
        }
        first_task = next(iter(tasks.values()))
        first_runtime = provider_runtimes[first_task]
        (case_directory / "success.json").write_text(json.dumps({
            "gate": "acceptance-native", "status": "passed", "provider": case.provider,
            "mode": case.permission, "scenario": case.scenario,
            "requested_model": requested_model, "requested_effort": requested_effort,
            "tasks": tasks,
            "provider_sessions": {alias: session for alias in aliases},
            "provider_versions": {
                task_id: identity["version"]
                for task_id, identity in provider_runtimes.items()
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
            "provider_task_id": first_task,
            "requested_model": requested_model,
            "requested_effort": requested_effort,
            "provider_executable": first_runtime["executable"],
            "provider_version": first_runtime["version"],
            "schema_version": 2, "representation": "installed-paths",
            "installed_executables": {name: "/fixture/" + name for name in ("delegate", "delegate-run", "pueue", "pueued")},
        }), encoding="utf-8")

    def make_matrix(
            self, root: Path, *, status: str = "BLOCKED", failed_index: int | None = None,
            with_cleanup: bool = True, requested_model: str | None = None,
            requested_effort: str | None = None) -> Path:
        (root / evidence_contract.CASE_ROOT_NAME).mkdir(parents=True, exist_ok=True)
        (root / evidence_contract.COMPACT_RECEIPT_ROOT_NAME).mkdir(parents=True, exist_ok=True)
        lines = [evidence_contract.MATRIX_HEADER]
        for index, case in enumerate(evidence_contract.EXPECTED_CASES):
            case_directory = native_evidence_directories.prepare_case_directory(root, case.case_id)
            row_status = status
            exit_code = 2
            if failed_index == index:
                row_status, exit_code = "FAIL", 1
                (case_directory / "failure.json").write_text(json.dumps({
                    "gate": "acceptance-native", "status": "failed", "provider": case.provider,
                    "scenario": case.scenario, "requested_model": requested_model,
                    "requested_effort": requested_effort,
                }), encoding="utf-8")
                (case_directory / "raw-provider-output").write_text(
                    "provider secret must remain in unresolved raw evidence", encoding="utf-8")
            elif status == "PASS":
                exit_code = 0
                self.write_pass_case(
                    index, case, case_directory, requested_model, requested_effort,
                )
            else:
                (case_directory / "failure.json").write_text(json.dumps({
                    "gate": "acceptance-native", "status": "BLOCKED", "provider": case.provider,
                    "scenario": case.scenario, "requested_model": requested_model,
                    "requested_effort": requested_effort, "error": "do not copy this detail",
                }), encoding="utf-8")
            if with_cleanup and row_status == "PASS":
                (case_directory / "cleanup.json").write_text(json.dumps({
                    "status": "removed", "supervisor_shutdown_observed": True,
                    "raw_process_captures": "removed",
                }), encoding="utf-8")
            lines.append("\t".join((case.case_id, case.provider, case.permission,
                                     case.scenario, str(exit_code), row_status,
                                     case.case_output)) + "\n")
        matrix = root / evidence_contract.CASE_MATRIX_NAME
        matrix.write_text("".join(lines), encoding="ascii")
        return matrix

    def build(self, *, status="BLOCKED", require_pass=False, failed_index=None,
              root=None, with_cleanup=True, retention_count=None,
              requested_model=None, requested_effort=None):
        target = root or self.root / "native-aggregate-current"
        matrix = self.make_matrix(
            target, status=status, failed_index=failed_index, with_cleanup=with_cleanup,
            requested_model=requested_model, requested_effort=requested_effort,
        )
        return native_evidence_aggregate.build_aggregate(
            target, matrix, target / evidence_contract.AGGREGATE_RECEIPT_NAME,
            tag="v1.2.3", source_revision="a" * 40, require_pass=require_pass,
            retention_count=retention_count,
        )



class MatrixTestCase(unittest.TestCase):
    def setUp(self):
        self.temporary = tempfile.TemporaryDirectory(prefix="native-evidence-test-")
        self.root = Path(self.temporary.name).resolve(strict=True)
        self.matrix = MatrixFixture(self.root)

    def tearDown(self):
        self.temporary.cleanup()
