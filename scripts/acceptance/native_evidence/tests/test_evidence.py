"""Deterministic tests for native acceptance matrix evidence."""

from __future__ import annotations

import hashlib
import json
from pathlib import Path
import unittest
from unittest.mock import patch
import sys

if __package__ in {None, ""}:
    sys.path.insert(0, str(Path(__file__).resolve().parents[4]))


repository_root = str(Path(__file__).resolve().parents[4])
if repository_root not in sys.path:
    sys.path.insert(0, repository_root)

import scripts.acceptance.native_evidence.aggregate as native_evidence_aggregate
import scripts.acceptance.native_evidence.directories as native_evidence_directories
import scripts.acceptance.native_evidence.filesystem as native_evidence_filesystem
from scripts.acceptance.testing.record_fixtures import object_at
from scripts.acceptance.directories import journal as cleanup_journal
from scripts.acceptance.native_evidence import cases as case_operations
from scripts.acceptance.native_evidence import contract as evidence_contract
from scripts.acceptance.native_evidence import validation as evidence_validation
from scripts.acceptance.native_evidence.tests.matrix import MatrixTestCase


def _first_receipt_path(value: object) -> str:
    path = object_at(value, "cases", 0)["receipt_path"]
    assert isinstance(path, str), "aggregate case receipt path is not text"
    return path


class NativeAcceptanceEvidenceTests(MatrixTestCase):
    def test_prepared_case_directory_binds_empty_identity_and_definition(self):
        root = self.root / "prepared-case"
        (root / evidence_contract.CASE_ROOT_NAME).mkdir(parents=True)
        definition = evidence_contract.EXPECTED_CASES[0]
        case_directory = native_evidence_directories.prepare_case_directory(root, definition.case_id)

        self.assertEqual(
            native_evidence_directories.validate_prepared_case_directory(
                case_directory, definition.provider, definition.permission, definition.scenario),
            case_directory,
        )

        (case_directory / "unexpected").write_text("partial evidence", encoding="utf-8")
        with self.assertRaisesRegex(evidence_contract.EvidenceError, "prepared_case_directory_not_empty"):
            native_evidence_directories.validate_prepared_case_directory(
                case_directory, definition.provider, definition.permission, definition.scenario)

    def test_prepared_case_directory_rejects_symlinked_parent(self):
        physical_parent = self.root / "physical-parent"
        physical_parent.mkdir()
        alias = self.root / "parent-alias"
        alias.symlink_to(physical_parent, target_is_directory=True)
        root = alias / "aggregate"
        (root / evidence_contract.CASE_ROOT_NAME).mkdir(parents=True)

        with self.assertRaisesRegex(evidence_contract.EvidenceError, "evidence_path_symlink"):
            native_evidence_directories.prepare_case_directory(root, evidence_contract.EXPECTED_CASES[0].case_id)

    def test_prepared_case_directory_rejects_definition_or_identity_drift(self):
        root = self.root / "prepared-case-drift"
        (root / evidence_contract.CASE_ROOT_NAME).mkdir(parents=True)
        definition = evidence_contract.EXPECTED_CASES[0]
        case_directory = native_evidence_directories.prepare_case_directory(root, definition.case_id)

        with self.assertRaisesRegex(evidence_contract.EvidenceError, "prepared_case_definition_mismatch"):
            native_evidence_directories.validate_prepared_case_directory(
                case_directory, "claude:print", definition.permission, definition.scenario)

        previous = root / "previous-case-directory"
        case_directory.rename(previous)
        case_directory.mkdir()
        with self.assertRaisesRegex(evidence_contract.EvidenceError, "prepared_case_identity_changed"):
            native_evidence_directories.validate_prepared_case_directory(
                case_directory, definition.provider, definition.permission, definition.scenario)

    def test_matrix_completeness_and_blocked_scope(self):
        incomplete_root = self.root / "native-aggregate-incomplete"
        incomplete_matrix = self.matrix.make_matrix(incomplete_root)
        incomplete = self.root / "incomplete.tsv"
        lines = incomplete_matrix.read_text(encoding="ascii").splitlines(True)
        incomplete.write_text("".join(lines[:-1]), encoding="ascii")
        with self.assertRaisesRegex(evidence_contract.EvidenceError, "case_matrix_incomplete"):
            native_evidence_aggregate._parse_matrix(incomplete)

        root = self.root / "native-aggregate-blocked"
        value, code = self.matrix.build(root=root, require_pass=True)
        self.assertEqual(code, 2)
        self.assertEqual(value["status"], "BLOCKED")
        self.assertTrue(value["matrix_complete"])
        self.assertEqual(value["case_count"], len(evidence_contract.EXPECTED_CASES))
        self.assertEqual(value["blocked_scope"], "authentication-or-prerequisite-only")
        self.assertTrue(all(item["status"] == "BLOCKED" for item in value["cases"]))
        self.assertEqual(len(list((root / evidence_contract.CASE_ROOT_NAME).iterdir())), 0)
        for case in value["cases"]:
            compact = json.loads(Path(case["receipt_path"]).read_text(encoding="utf-8"))
            self.assertEqual(compact["blocked_scope"], "authentication-or-prerequisite")
            self.assertNotIn("do not copy this detail", json.dumps(compact))

    def test_digest_tampering_is_rejected(self):
        root = self.root / "native-aggregate-pass"
        _, code = self.matrix.build(root=root, status="PASS")
        self.assertEqual(code, 0)
        aggregate = root / evidence_contract.AGGREGATE_RECEIPT_NAME
        value, _ = evidence_validation.validate_aggregate_receipt(aggregate)
        compact = Path(_first_receipt_path(value))
        compact.write_text(compact.read_text(encoding="utf-8") + "tampered\n", encoding="utf-8")
        with self.assertRaisesRegex(evidence_contract.EvidenceError, "aggregate_case_digest_mismatch"):
            evidence_validation.validate_aggregate_receipt(aggregate)

    def test_success_cleanup_retains_compact_receipts_and_cleanup_journals(self):
        root = self.root / "native-aggregate-pass"
        value, code = self.matrix.build(root=root, status="PASS")
        self.assertEqual(code, 0)
        self.assertEqual(value["evidence"]["case_raw"]["before"]["count"], 3 * len(evidence_contract.EXPECTED_CASES))
        self.assertEqual(value["evidence"]["case_raw"]["after"]["count"], 0)
        compact_root = root / evidence_contract.COMPACT_RECEIPT_ROOT_NAME
        self.assertEqual(len(list(compact_root.glob("case-*.json"))), 2 * len(evidence_contract.EXPECTED_CASES))
        self.assertEqual(len(list(compact_root.glob("*.cleanup.json"))), len(evidence_contract.EXPECTED_CASES))
        self.assertEqual(len(list(compact_root.glob("*.cleanup.json.lock"))), len(evidence_contract.EXPECTED_CASES))
        self.assertEqual(list((root / evidence_contract.CASE_ROOT_NAME).iterdir()), [])
        compact = json.loads(Path(_first_receipt_path(value)).read_text(encoding="utf-8"))
        self.assertEqual(compact["source_proof"]["requested_options_state"], "recorded")
        self.assertIsNone(compact["source_proof"]["requested_model"])
        self.assertIsNone(compact["source_proof"]["requested_effort"])

    def test_requested_model_and_effort_survive_raw_cleanup_and_replay(self):
        root = self.root / "native-aggregate-requested-options"
        value, code = self.matrix.build(
            root=root, status="PASS", requested_model="openrouter/openai/gpt-5",
            requested_effort="high",
        )
        self.assertEqual(code, 0)
        compact_path = Path(_first_receipt_path(value))
        compact = json.loads(compact_path.read_text(encoding="utf-8"))
        proof = compact["source_proof"]
        self.assertEqual(proof["requested_options_state"], "recorded")
        self.assertEqual(proof["requested_model"], "openrouter/openai/gpt-5")
        self.assertEqual(proof["requested_effort"], "high")
        for key in ("requested_options_state", "requested_model", "requested_effort"):
            self.assertNotIn(key, compact)
        self.assertEqual(compact["cleanup"]["raw_after"]["file_count"], 0)
        replayed, replay_code = evidence_validation.validate_aggregate_receipt(
            root / evidence_contract.AGGREGATE_RECEIPT_NAME,
        )
        self.assertRegex(replay_code, r"^[0-9a-f]{64}$")
        replayed_compact = json.loads(
            Path(_first_receipt_path(replayed)).read_text(encoding="utf-8"),
        )
        self.assertEqual(replayed_compact["source_proof"]["requested_model"], proof["requested_model"])
        self.assertEqual(replayed_compact["source_proof"]["requested_effort"], proof["requested_effort"])

    def test_missing_or_invalid_requested_options_refuse_cleanup(self):
        cases = (
            ("missing", lambda value: value.pop("requested_effort")),
            ("invalid", lambda value: value.__setitem__("requested_model", {"bad": True})),
        )
        for label, mutate in cases:
            with self.subTest(label=label):
                root = self.root / f"native-aggregate-requested-options-{label}"
                matrix = self.matrix.make_matrix(root, status="PASS")
                source = root / evidence_contract.EXPECTED_CASES[0].case_output / "success.json"
                value = json.loads(source.read_text(encoding="utf-8"))
                mutate(value)
                source.write_text(json.dumps(value), encoding="utf-8")

                aggregate, code = native_evidence_aggregate.build_aggregate(
                    root, matrix, root / evidence_contract.AGGREGATE_RECEIPT_NAME,
                    tag="v1.2.3", source_revision="a" * 40,
                )
                self.assertEqual(code, 1)
                self.assertEqual(aggregate["status"], "FAIL")
                self.assertEqual(object_at(aggregate, "cases", 0)["evidence_status"], "UNRESOLVED")
                case_directory = root / evidence_contract.EXPECTED_CASES[0].case_output
                self.assertTrue((case_directory / "success.json").is_file())
                compact = json.loads(Path(_first_receipt_path(aggregate)).read_text())
                self.assertEqual(compact["source_proof"]["requested_options_state"], label)
                self.assertIsNone(compact["source_proof"]["requested_model"])
                self.assertIsNone(compact["source_proof"]["requested_effort"])
                self.assertEqual(compact["evidence_error"],
                                 f"source_requested_options_{label}")

    def test_requested_option_provenance_tampering_is_rejected(self):
        root = self.root / "native-aggregate-requested-options-tamper"
        value, code = self.matrix.build(root=root, status="PASS", requested_model="model-a")
        self.assertEqual(code, 0)
        aggregate_path = root / evidence_contract.AGGREGATE_RECEIPT_NAME
        aggregate = json.loads(aggregate_path.read_text(encoding="utf-8"))
        compact_path = Path(_first_receipt_path(aggregate))
        compact = json.loads(compact_path.read_text(encoding="utf-8"))
        compact["source_proof"]["requested_model"] = "model-b"
        compact_path.write_text(json.dumps(compact), encoding="utf-8")
        object_at(aggregate, "cases", 0)["receipt_sha256"] = hashlib.sha256(
            compact_path.read_bytes(),
        ).hexdigest()
        aggregate_path.write_text(json.dumps(aggregate), encoding="utf-8")

        with self.assertRaisesRegex(evidence_contract.EvidenceError,
                                   "aggregate_case_cleanup_journal_invalid"):
            evidence_validation.validate_aggregate_receipt(aggregate_path)

    def test_requested_options_must_match_binding_before_cleanup(self):
        root = self.root / "native-aggregate-requested-options-binding-mismatch"
        matrix = self.matrix.make_matrix(root, status="PASS", requested_model="model-a")
        binding_path = root / evidence_contract.EXPECTED_CASES[0].case_output / "binding.json"
        binding = json.loads(binding_path.read_text(encoding="utf-8"))
        binding["requested_model"] = "model-b"
        binding_path.write_text(json.dumps(binding), encoding="utf-8")

        aggregate, code = native_evidence_aggregate.build_aggregate(
            root, matrix, root / evidence_contract.AGGREGATE_RECEIPT_NAME,
            tag="v1.2.3", source_revision="a" * 40,
        )
        self.assertEqual(code, 1)
        self.assertEqual(object_at(aggregate, "cases", 0)["evidence_status"], "UNRESOLVED")
        compact = json.loads(
            Path(_first_receipt_path(aggregate)).read_text(encoding="utf-8"),
        )
        self.assertEqual(compact["source_proof"]["requested_options_state"], "invalid")
        self.assertEqual(compact["evidence_error"], "source_requested_options_invalid")
        self.assertTrue(binding_path.is_file())

    def test_interrupted_replay_binds_requested_options_before_raw_deletion(self):
        root = self.root / "native-aggregate-requested-options-pending"
        matrix = self.matrix.make_matrix(root, status="PASS", requested_model="model-a")
        definition = evidence_contract.EXPECTED_CASES[0]
        case_directory = root / definition.case_output
        source = case_directory / "success.json"
        original_source = source.read_bytes()
        with patch.object(case_operations, "resume_directory_cleanup",
                          side_effect=RuntimeError("interrupted before cleanup")):
            with self.assertRaisesRegex(evidence_contract.EvidenceError, "case_cleanup_journal_invalid"):
                native_evidence_aggregate.build_aggregate(
                    root, matrix, root / evidence_contract.AGGREGATE_RECEIPT_NAME,
                    tag="v1.2.3", source_revision="a" * 40,
                )

        compact_path = root / evidence_contract.COMPACT_RECEIPT_ROOT_NAME / f"{definition.case_id}.json"
        compact_bytes = compact_path.read_bytes()
        compact = json.loads(compact_bytes)
        self.assertNotIn("requested_model", compact)
        compact["source_proof"]["requested_model"] = "model-b"
        compact_path.write_text(json.dumps(compact), encoding="utf-8")
        row = evidence_contract.MatrixRow(definition, 0, "PASS")
        with patch.object(case_operations, "resume_directory_cleanup") as cleanup:
            replayed = case_operations._replay_prepared_case(
                compact_path, case_directory, root / evidence_contract.CASE_ROOT_NAME,
                root / evidence_contract.CASE_CLEANUP_ROOT_NAME, row,
            )
        self.assertIsNone(replayed)
        cleanup.assert_not_called()
        self.assertEqual(source.read_bytes(), original_source)

        compact_path.write_bytes(compact_bytes)
        replayed = case_operations._replay_prepared_case(
            compact_path, case_directory, root / evidence_contract.CASE_ROOT_NAME,
            root / evidence_contract.CASE_CLEANUP_ROOT_NAME, row,
        )
        self.assertIsNotNone(replayed)
        self.assertFalse(case_directory.exists())
        final = json.loads(compact_path.read_text(encoding="utf-8"))
        self.assertEqual(final["source_proof"]["requested_model"], "model-a")

    def test_compact_terminal_receipt_is_published_before_cleanup(self):
        root = self.root / "native-aggregate-order"
        observed: list[str] = []
        original = cleanup_journal.prepare_directory_cleanup

        def prepare(journal, label, identity, quarantine_parent, authorization):
            compact = Path(journal).with_name(Path(journal).name.replace(".cleanup.json", ".json"))
            value = json.loads(compact.read_text(encoding="utf-8"))
            observed.append(value["terminal_state"])
            self.assertEqual(value["raw_deletion"]["authority"], "DirectoryCleanup")
            self.assertEqual(value["raw_deletion"]["authorization_sha256"], authorization)
            self.assertEqual(value["raw_deletion"]["journal_path"], str(Path(journal).resolve()))
            return original(journal, label, identity, quarantine_parent, authorization)

        with patch.object(case_operations, "prepare_directory_cleanup", side_effect=prepare):
            value, code = self.matrix.build(root=root, status="PASS")
        self.assertEqual(code, 0)
        self.assertEqual(observed, ["published-before-cleanup"] * len(evidence_contract.EXPECTED_CASES))
        self.assertTrue(all(
            json.loads(Path(case["receipt_path"]).read_text(encoding="utf-8"))["source_proof"]
            ["binary_identities"]["state"] == "complete"
            for case in value["cases"]
        ))

    def test_compact_proof_accepts_exact_per_task_provider_runtime_drift(self):
        root = self.root / "native-aggregate-runtime-drift"
        value, code = self.matrix.build(root=root, status="PASS")
        self.assertEqual(code, 0)
        compact = json.loads(Path(_first_receipt_path(value)).read_text(encoding="utf-8"))
        binaries = compact["source_proof"]["binary_identities"]
        runtimes = binaries["provider_runtime_identities"]
        self.assertEqual(len(runtimes), 2)
        self.assertEqual({identity["version"] for identity in runtimes.values()}, {"1.0", "1.1"})
        self.assertTrue(all("sha256" not in identity for identity in runtimes.values()))
        first = binaries["provider_binding"]
        self.assertEqual(runtimes[first["task_id"]], {
            "executable": first["executable"],
            "version": first["version"],
        })

    def test_pass_requires_exact_provider_runtime_task_coverage(self):
        root = self.root / "native-aggregate-runtime-coverage"
        matrix = self.matrix.make_matrix(root, status="PASS")
        case_directory = root / evidence_contract.EXPECTED_CASES[0].case_output
        source = case_directory / "success.json"
        value = json.loads(source.read_text(encoding="utf-8"))
        value["provider_runtime_identities"].pop(value["tasks"]["resume"])
        source.write_text(json.dumps(value), encoding="utf-8")

        aggregate, code = native_evidence_aggregate.build_aggregate(
            root, matrix, root / evidence_contract.AGGREGATE_RECEIPT_NAME,
            tag="v1.2.3", source_revision="a" * 40,
        )
        self.assertEqual(code, 1)
        self.assertEqual(object_at(aggregate, "cases", 0)["evidence_status"], "UNRESOLVED")
        self.assertTrue(case_directory.is_dir())

    def test_pass_rejects_first_binding_runtime_mismatch(self):
        root = self.root / "native-aggregate-runtime-mismatch"
        matrix = self.matrix.make_matrix(root, status="PASS")
        case_directory = root / evidence_contract.EXPECTED_CASES[0].case_output
        binding = case_directory / "binding.json"
        value = json.loads(binding.read_text(encoding="utf-8"))
        value["provider_executable"] = "/foreign/provider"
        binding.write_text(json.dumps(value), encoding="utf-8")

        aggregate, code = native_evidence_aggregate.build_aggregate(
            root, matrix, root / evidence_contract.AGGREGATE_RECEIPT_NAME,
            tag="v1.2.3", source_revision="a" * 40,
        )
        self.assertEqual(code, 1)
        self.assertEqual(object_at(aggregate, "cases", 0)["evidence_status"], "UNRESOLVED")
        self.assertTrue(case_directory.is_dir())

    def test_replay_uses_terminal_receipts_after_matrix_removal(self):
        root = self.root / "native-aggregate-replay"
        matrix = self.matrix.make_matrix(root, status="PASS")
        first, first_code = native_evidence_aggregate.build_aggregate(
            root, matrix, root / evidence_contract.AGGREGATE_RECEIPT_NAME,
            tag="v1.2.3", source_revision="a" * 40,
        )
        self.assertEqual(first_code, 0)
        matrix.unlink()
        second, second_code = native_evidence_aggregate.build_aggregate(
            root, matrix, root / evidence_contract.AGGREGATE_RECEIPT_NAME,
            tag="v1.2.3", source_revision="a" * 40,
        )
        self.assertEqual(second_code, 0)
        self.assertEqual(second, first)

    def test_replay_reapplies_the_requested_pass_policy(self):
        root = self.root / "native-aggregate-policy-replay"
        first, first_code = self.matrix.build(root=root, require_pass=False)
        self.assertEqual(first_code, 0)
        receipt = root / evidence_contract.AGGREGATE_RECEIPT_NAME
        before = receipt.read_bytes()
        with self.assertRaisesRegex(evidence_contract.EvidenceError, "aggregate_policy_mismatch"):
            native_evidence_aggregate.build_aggregate(
                root, root / evidence_contract.CASE_MATRIX_NAME, receipt,
                tag="v1.2.3", source_revision="a" * 40, require_pass=True,
            )
        self.assertEqual(receipt.read_bytes(), before)
        self.assertFalse(first["policy"]["require_at_least_one_pass"])

    def test_terminal_aggregate_cannot_be_rebound_to_another_revision(self):
        root = self.root / "native-aggregate-revision-replay"
        self.matrix.build(root=root, status="PASS")
        receipt = root / evidence_contract.AGGREGATE_RECEIPT_NAME
        before = receipt.read_bytes()
        with self.assertRaisesRegex(evidence_contract.EvidenceError, "aggregate_existing_receipt_mismatch"):
            native_evidence_aggregate.build_aggregate(
                root, root / evidence_contract.CASE_MATRIX_NAME, receipt,
                tag="v1.2.3", source_revision="b" * 40,
            )
        self.assertEqual(receipt.read_bytes(), before)

    def test_replay_finishes_after_cleanup_before_final_case_receipt(self):
        root = self.root / "native-aggregate-replay-window"
        matrix = self.matrix.make_matrix(root, status="PASS")
        original = native_evidence_filesystem._write_atomic
        first_case = evidence_contract.EXPECTED_CASES[0].case_id
        interrupted = False

        def publish_then_interrupt(path, value):
            nonlocal interrupted
            if (not interrupted and Path(path).name == f"{first_case}.json"
                    and isinstance(value, dict)
                    and value.get("terminal_state") == "published-after-cleanup"):
                interrupted = True
                raise RuntimeError("simulated interruption after raw cleanup")
            return original(path, value)

        with patch.object(case_operations, "_write_atomic", side_effect=publish_then_interrupt):
            with self.assertRaisesRegex(RuntimeError, "simulated interruption"):
                native_evidence_aggregate.build_aggregate(
                    root, matrix, root / evidence_contract.AGGREGATE_RECEIPT_NAME,
                    tag="v1.2.3", source_revision="a" * 40,
                )
        self.assertFalse((root / evidence_contract.EXPECTED_CASES[0].case_output).exists())
        value, code = native_evidence_aggregate.build_aggregate(
            root, matrix, root / evidence_contract.AGGREGATE_RECEIPT_NAME,
            tag="v1.2.3", source_revision="a" * 40,
        )
        self.assertEqual(code, 0)
        self.assertEqual(value["status"], "PASS")
        self.assertEqual(value["unresolved_case_count"], 0)

    def test_replay_deletes_raw_evidence_moved_before_interruption(self):
        root = self.root / "native-aggregate-replay-moved"
        matrix = self.matrix.make_matrix(root, status="PASS")
        original = cleanup_journal._cleanup_empty
        interrupted = False

        def interrupt_once(value):
            nonlocal interrupted
            if not interrupted:
                interrupted = True
                raise RuntimeError("simulated interruption after isolation")
            return original(value)

        with patch.object(cleanup_journal, "_cleanup_empty", side_effect=interrupt_once):
            with self.assertRaisesRegex(evidence_contract.EvidenceError, "case_cleanup_journal_invalid"):
                native_evidence_aggregate.build_aggregate(
                    root, matrix, root / evidence_contract.AGGREGATE_RECEIPT_NAME,
                    tag="v1.2.3", source_revision="a" * 40,
                )
        retained = list((root / evidence_contract.CASE_CLEANUP_ROOT_NAME).rglob("success.json"))
        self.assertEqual(len(retained), 1)
        value, code = native_evidence_aggregate.build_aggregate(
            root, matrix, root / evidence_contract.AGGREGATE_RECEIPT_NAME,
            tag="v1.2.3", source_revision="a" * 40,
        )
        self.assertEqual((code, value["status"], value["unresolved_case_count"]), (0, "PASS", 0))
        self.assertFalse(any((root / evidence_contract.CASE_CLEANUP_ROOT_NAME).rglob("success.json")))

    def test_oversized_source_receipt_is_bounded_and_retained(self):
        root = self.root / "native-aggregate-oversized"
        matrix = self.matrix.make_matrix(root, status="PASS")
        first = root / evidence_contract.EXPECTED_CASES[0].case_output / "success.json"
        first.write_bytes(b"{" + b"x" * evidence_contract.MAX_INPUT_BYTES + b"}")
        value, code = native_evidence_aggregate.build_aggregate(
            root, matrix, root / evidence_contract.AGGREGATE_RECEIPT_NAME,
            tag="v1.2.3", source_revision="a" * 40,
        )
        self.assertEqual(code, 1)
        self.assertTrue((root / evidence_contract.EXPECTED_CASES[0].case_output).exists())
        self.assertEqual(object_at(value, "cases", 0)["evidence_status"], "UNRESOLVED")
        self.assertEqual(object_at(value, "cases", 0)["receipt_sha256"].__class__, str)

    def test_large_aggregate_replays_with_long_native_paths(self):
        root = self.root / ("native-path-" + "x" * 150) / ("nested-" + "y" * 150) / ("deeper-" + "z" * 200)
        self.matrix.build(root=root, status="PASS")
        receipt_path = root / evidence_contract.AGGREGATE_RECEIPT_NAME
        original = receipt_path.read_bytes()
        self.assertGreater(len(original), evidence_contract.MAX_RECEIPT_BYTES)
        self.assertLessEqual(len(original), evidence_contract.MAX_AGGREGATE_BYTES)

        value, code = native_evidence_aggregate.build_aggregate(
            root, root / evidence_contract.CASE_MATRIX_NAME, receipt_path,
            tag="v1.2.3", source_revision="a" * 40,
        )
        self.assertEqual((code, value["status"]), (0, "PASS"))
        self.assertEqual(receipt_path.read_bytes(), original)
    def test_oversized_aggregate_remains_bounded(self):
        receipt_path = self.root / evidence_contract.AGGREGATE_RECEIPT_NAME
        receipt_path.write_bytes(b" " * (evidence_contract.MAX_AGGREGATE_BYTES + 1))
        with self.assertRaisesRegex(evidence_contract.EvidenceError, "evidence_file_too_large"):
            evidence_validation.validate_aggregate_receipt(receipt_path)

    def test_individual_receipt_write_bound_is_unchanged(self):
        receipt_path = self.root / "individual.json"
        with self.assertRaisesRegex(evidence_contract.EvidenceError, "receipt_too_large"):
            native_evidence_filesystem._write_atomic(receipt_path, {"data": "x" * evidence_contract.MAX_RECEIPT_BYTES})
        self.assertFalse(receipt_path.exists())

    def test_unresolved_failure_preserves_raw_evidence(self):
        root = self.root / "native-aggregate-failure"
        value, code = self.matrix.build(root=root, status="PASS", failed_index=0)
        self.assertEqual(code, 1)
        self.assertEqual(value["status"], "FAIL")
        failed_case = root / evidence_contract.EXPECTED_CASES[0].case_output
        self.assertTrue((failed_case / "raw-provider-output").is_file())
        compact = root / evidence_contract.COMPACT_RECEIPT_ROOT_NAME / f"{evidence_contract.EXPECTED_CASES[0].case_id}.json"
        self.assertNotIn("provider secret", compact.read_text(encoding="utf-8"))
        self.assertEqual(value["unresolved_case_count"], 1)
        case = dict(object_at(value, "cases", 0))
        proof = evidence_contract._validate_case_proof_identity(case, json.loads(compact.read_bytes()))
        sessions = evidence_contract._validate_case_sessions(proof)
        binaries = evidence_contract._validate_case_binaries(case, proof)
        evidence_contract._validate_case_completion(case, proof, sessions, binaries)
        case["evidence_status"] = "RESOLVED"
        with self.assertRaisesRegex(evidence_contract.EvidenceError, "aggregate_failure_proof_scope_invalid"):
            evidence_contract._validate_case_completion(case, proof, sessions, binaries)

    def test_unresolved_retention_rejects_contradictory_terminal_facts(self):
        root = self.root / "native-retention-facts"
        self.matrix.build(root=root, status="PASS", failed_index=0)
        compact = root / evidence_contract.COMPACT_RECEIPT_ROOT_NAME / f"{evidence_contract.EXPECTED_CASES[0].case_id}.json"
        original = compact.read_bytes()
        evidence_validation._validate_case_cleanup(root, json.loads(original))
        changes = (("terminal_state", "unknown"), ("terminal_state", "published-before-cleanup"),
                   ("terminal_state", "published-after-cleanup"), ("raw_deleted", True),
                   ("journal_path", ""), ("journal_sha256", ""), ("authorization_sha256", ""))
        for field, value in changes:
            with self.subTest(field=field, value=value):
                changed = json.loads(original)
                target = changed if field == "terminal_state" else changed[
                    "cleanup" if field == "raw_deleted" else "raw_deletion"]
                target[field] = value
                with self.assertRaisesRegex(evidence_contract.EvidenceError,
                                            "aggregate_case_cleanup_identity_invalid"):
                    evidence_validation._validate_case_cleanup(root, changed)
        self.assertEqual(compact.read_bytes(), original)

    def test_blocked_cleanup_retention_preserves_raw_evidence(self):
        root = self.root / "native-aggregate-blocked-raw"
        matrix = self.matrix.make_matrix(root)
        case_directory = root / evidence_contract.EXPECTED_CASES[0].case_output
        (case_directory / "cleanup.json").write_text(json.dumps({
            "status": "removed", "supervisor_shutdown_observed": True,
            "raw_process_captures": "retained",
        }), encoding="utf-8")
        raw = case_directory / "raw-provider-output"
        raw.write_text("blocked raw evidence", encoding="utf-8")
        value, code = native_evidence_aggregate.build_aggregate(
            root, matrix, root / evidence_contract.AGGREGATE_RECEIPT_NAME,
            tag="v1.2.3", source_revision="a" * 40,
        )
        self.assertEqual(code, 1)
        self.assertEqual(value["status"], "FAIL")
        self.assertTrue(raw.is_file())
        self.assertEqual(object_at(value, "cases", 0)["evidence_status"], "UNRESOLVED")

    def test_replaced_case_directory_is_not_removed(self):
        root = self.root / "native-aggregate-replaced"
        matrix = self.matrix.make_matrix(root, status="PASS")
        case_directory = root / evidence_contract.EXPECTED_CASES[0].case_output
        replacement = self.root / "replacement"
        replacement.mkdir()
        case_directory.rename(self.root / "original-case")
        case_directory.symlink_to(replacement, target_is_directory=True)
        value, code = native_evidence_aggregate.build_aggregate(
            root, matrix, root / evidence_contract.AGGREGATE_RECEIPT_NAME,
            tag="v1.2.3", source_revision="a" * 40,
        )
        self.assertEqual(code, 1)
        self.assertEqual(object_at(value, "cases", 0)["evidence_status"], "UNRESOLVED")
        self.assertTrue(case_directory.is_symlink())

    def test_regular_case_replacement_after_creation_is_not_removed(self):
        root = self.root / "native-aggregate-replaced-directory"
        matrix = self.matrix.make_matrix(root, status="PASS")
        case_directory = root / evidence_contract.EXPECTED_CASES[0].case_output
        original = self.root / "original-owned-case"
        case_directory.rename(original)
        case_directory.mkdir()
        marker = case_directory / "replacement-marker"
        marker.write_text("retain replacement", encoding="utf-8")
        value, code = native_evidence_aggregate.build_aggregate(
            root, matrix, root / evidence_contract.AGGREGATE_RECEIPT_NAME,
            tag="v1.2.3", source_revision="a" * 40,
        )
        self.assertEqual(code, 1)
        self.assertEqual(object_at(value, "cases", 0)["evidence_status"], "UNRESOLVED")
        self.assertTrue(marker.is_file())
        self.assertTrue(original.is_dir())

    def test_pass_requires_exact_provider_session_identities(self):
        root = self.root / "native-aggregate-missing-session"
        matrix = self.matrix.make_matrix(root, status="PASS")
        source = root / evidence_contract.EXPECTED_CASES[0].case_output / "success.json"
        value = json.loads(source.read_text(encoding="utf-8"))
        value.pop("provider_sessions")
        source.write_text(json.dumps(value), encoding="utf-8")
        aggregate, code = native_evidence_aggregate.build_aggregate(
            root, matrix, root / evidence_contract.AGGREGATE_RECEIPT_NAME,
            tag="v1.2.3", source_revision="a" * 40,
        )
        self.assertEqual(code, 1)
        self.assertEqual(object_at(aggregate, "cases", 0)["evidence_status"], "UNRESOLVED")
        self.assertTrue((root / evidence_contract.EXPECTED_CASES[0].case_output).is_dir())

    def test_pass_rejects_broken_task_session_continuity_before_raw_cleanup(self):
        root = self.root / "native-aggregate-session-discontinuity"
        matrix = self.matrix.make_matrix(root, status="PASS")
        case_directory = root / evidence_contract.EXPECTED_CASES[0].case_output
        source = case_directory / "success.json"
        value = json.loads(source.read_text(encoding="utf-8"))
        value["provider_sessions"]["resume"] = "different-session"
        source.write_text(json.dumps(value), encoding="utf-8")

        aggregate, code = native_evidence_aggregate.build_aggregate(
            root, matrix, root / evidence_contract.AGGREGATE_RECEIPT_NAME,
            tag="v1.2.3", source_revision="a" * 40,
        )
        self.assertEqual(code, 1)
        self.assertEqual(object_at(aggregate, "cases", 0)["evidence_status"], "UNRESOLVED")
        self.assertTrue((case_directory / "success.json").is_file())


if __name__ == "__main__":
    unittest.main()
