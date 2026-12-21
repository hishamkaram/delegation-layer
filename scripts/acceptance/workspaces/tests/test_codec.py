"""Match Go checkpoint encodings and historical digests."""

from __future__ import annotations
from copy import deepcopy
import unittest

from scripts.acceptance.testing.record_fixtures import object_at
from scripts.acceptance.evidence.digests import sha
from scripts.acceptance.evidence.validation import AcceptanceFailure
from scripts.acceptance.workspaces import checkpoint_records as records
from scripts.acceptance.workspaces import specification as specification
from scripts.acceptance.workspaces.tests.checkpoint import GO_CHECKPOINT
from scripts.acceptance.workspaces.tests.checkpoint import GO_REMOVAL
from scripts.acceptance.workspaces.tests.checkpoint import GO_ROOT
from scripts.acceptance.workspaces.tests.checkpoint import attempt
from scripts.acceptance.workspaces.tests.checkpoint import candidate
from scripts.acceptance.workspaces.tests.checkpoint import checkpointed_receipt
from scripts.acceptance.workspaces.tests.checkpoint import commit_payload
from scripts.acceptance.workspaces.tests.checkpoint import go_request
from scripts.acceptance.workspaces.tests.checkpoint import managed_request
from scripts.acceptance.workspaces.tests.checkpoint import managed_target
from scripts.acceptance.workspaces.tests.checkpoint import ordinary_request
from scripts.acceptance.workspaces.tests.checkpoint import ordinary_target
from scripts.acceptance.workspaces.tests.checkpoint import removal_request
from scripts.acceptance.workspaces.tests.checkpoint import request_bytes


# Owned by internal/workspace/contract/request_test.go: the
# historical request digests recorded before checkpoint kinds existed.
HISTORICAL_DIGESTS = {
    "provision": "dbcc08af17c014a0b6bad2720c3228358010f6d3510596f7293ad8fb4294a66f",
    "capture": "27c367f214d1f16117250ae4ec19e5204ad110829472dbb4deefbcde06cdcd21",
    "verify": "1f5b3616fa9e24d029f4815f3ed0960576de15aa83914105df65aad2ec58c3c7",
    "remove": "8e959a48d758e87fa37dc22a21b22aec3db296718cbf42fae98357194e782863",
    "forget": "e286566de374bed41635ddf97d6588a45e40445d932e3e58f5c9619447b279c9",
}

# Produced by go1.27.2 task.MarshalCanonical (now controlrecord.MarshalCanonical)
# after the contract validators accepted the same values.
GO_DIGESTS = {
    "request-ordinary": "19b429fa1cbf4f1a9a3065a95b9f4476feb94f397334de705bc418488f32123b",
    "request-managed": "3c5aafc2b3e0f610f35e70fbc64030975efa2809103bc89f3de45751ab543ef9",
    "request-removal": "eca0079f53910ccac941304b00568696f92d3cc9146a109e9cb8c9e5e6bfa5fb",
    "candidate-ordinary": "3d94ca6727af8d3abb2a30869f55505f0264444c4cea38f581dca2bd9331d373",
    "candidate-managed": "40183850b52e430b2eb58b208a7c7cdda60f957fd23612e8d4fbcc7f9e5c6240",
    "receipt-checkpointed": "c7d84dbec306d0eaaf195e4168357afa2f782796c0ca090fa4e8bf3bb0ef145d",
    "receipt-unavailable": "5fd7f9ea5987d8fc7b5596f5e7647c66159ccc243d9ac7b95ae3e1989353f8e2",
    "removal-attempt": "87d1d278d7ca256b1e45bcc60e7bf9a5d1a66312554c2002878f515e6d26ddbc",
    "removal-receipt-removed": "aab25e8f1fa21fcb8a4c7c831c611dfd0c25b9854bcc5ee8533226b9c2ba600b",
    "removal-receipt-unavailable": "747a659532c43f7b4efd47820e0aeec4369907f358bb086f49106ab18c2495e8",
}


class CheckpointCodecParityTests(unittest.TestCase):
    def test_installed_operation_identity_omits_digest_in_go_order(self) -> None:
        legacy = request_bytes(go_request("capture"))
        request = go_request("capture")
        del request["worker_sha256"]
        request["executable_identity"] = "installed-path-v1"
        expected = legacy.replace(
            b'"worker_sha256":"' + b"6" * 64 + b'"',
            b'"executable_identity":"installed-path-v1"')
        self.assertEqual(request_bytes(request), expected)
        request["worker_sha256"] = ""
        self.assertEqual(request_bytes(request), expected)

    def test_operation_identity_refuses_unknown_mixed_null_and_truncated_legacy(self) -> None:
        for changes in (
                {"executable_identity": "unknown"},
                {"executable_identity": None},
                {"executable_identity": "installed-path-v1"},
                {"executable_identity": "installed-path-v1", "worker_sha256": None},
                {"worker_sha256": ""},
        ):
            with self.subTest(changes=changes):
                request = go_request("capture")
                request.update(changes)
                with self.assertRaises(AcceptanceFailure):
                    request_bytes(request)
        request = go_request("capture")
        del request["worker_sha256"]
        with self.assertRaises(AcceptanceFailure):
            request_bytes(request)

    def test_malformed_subject_and_operation_kinds_are_protocol_failures(self) -> None:
        for invalid in ([], {}, None):
            subject = {"kind": invalid, "id": GO_CHECKPOINT, "sha256": "a" * 64}
            for validate in (specification._canonical_workspace_subject,
                             specification._canonical_operation_subject):
                with self.subTest(validator=validate.__name__, invalid=invalid):
                    with self.assertRaisesRegex(AcceptanceFailure, "subject kind is invalid"):
                        validate(subject, "subject")
            request = go_request("capture")
            request["kind"] = invalid
            with self.subTest(operation_kind=invalid):
                with self.assertRaisesRegex(AcceptanceFailure, "kind is invalid"):
                    request_bytes(request)

    def test_malformed_checkpoint_format_and_status_are_protocol_failures(self) -> None:
        request = ordinary_request()
        digest = sha(request_bytes(request))
        for invalid in ([], {}, None):
            target = ordinary_target()
            source = target["source"]
            assert isinstance(source, dict)
            source["ObjectFormat"] = invalid
            with self.subTest(object_format=invalid):
                with self.assertRaisesRegex(AcceptanceFailure, "object format is invalid"):
                    records.canonical_checkpoint_candidate_bytes(
                        candidate(request, digest, target), request, digest, "candidate")
            receipt = checkpointed_receipt(
                candidate(request, digest, ordinary_target()), "f" * 64, "0" * 64)
            receipt["status"] = invalid
            with self.subTest(status=invalid):
                with self.assertRaisesRegex(AcceptanceFailure, "status is invalid"):
                    records.canonical_checkpoint_receipt_bytes(receipt, request, digest, "receipt")

    def test_malformed_closure_and_result_states_are_protocol_failures(self) -> None:
        for invalid in ([], {}, None):
            closure = {"schema_version": 1, "workspace_id": GO_CHECKPOINT,
                       "sequence": 1, "disposition": invalid}
            with self.subTest(disposition=invalid):
                with self.assertRaisesRegex(AcceptanceFailure, "disposition is invalid"):
                    specification._canonical_workspace_closure_bytes(
                        closure, GO_CHECKPOINT, 1, "closure")
            result = {"schema_version": 1, "operation_id": GO_CHECKPOINT,
                      "request_sha256": "a" * 64, "status": invalid}
            with self.subTest(result_status=invalid):
                with self.assertRaisesRegex(AcceptanceFailure, "binding is invalid"):
                    specification._canonical_operation_result_bytes(
                        result, GO_CHECKPOINT, "a" * 64, "capture", "result")

    def test_historical_kinds_keep_go_owned_digests_and_workspace_scope(self) -> None:
        for kind, digest in HISTORICAL_DIGESTS.items():
            with self.subTest(kind=kind):
                self.assertEqual(sha(request_bytes(go_request(kind))), digest)
                for selection in ({"kind": "managed"}, ordinary_request()["checkpoint"], None):
                    invalid = go_request(kind)
                    invalid["checkpoint"] = selection
                    with self.assertRaises(AcceptanceFailure):
                        request_bytes(invalid)
                invalid = go_request(kind)
                invalid["workspace_id"] = ""
                with self.assertRaises(AcceptanceFailure):
                    request_bytes(invalid)

    def test_checkpoint_requests_match_go_bytes(self) -> None:
        ordinary = request_bytes(ordinary_request())
        self.assertEqual(sha(ordinary), GO_DIGESTS["request-ordinary"])
        self.assertIn(b'"workspace_id":""', ordinary)
        managed = request_bytes(managed_request())
        self.assertEqual(sha(managed), GO_DIGESTS["request-managed"])
        self.assertTrue(managed.endswith(b'"checkpoint":{"kind":"managed"}}\n'))
        removal = request_bytes(removal_request(GO_CHECKPOINT, sha(ordinary)))
        self.assertEqual(sha(removal), GO_DIGESTS["request-removal"])
        self.assertNotIn(b'"checkpoint"', removal)

    def test_checkpoint_request_scope_refusals(self) -> None:
        def ordinary(**changes: object) -> dict[str, object]:
            request = ordinary_request()
            object_at(request, "checkpoint").update(changes)
            return request

        managed_with_workspace = ordinary_request()
        managed_with_workspace["workspace_id"] = "3" * 32
        foreign_managed = managed_request()
        foreign_managed["workspace_id"] = "not-a-workspace"
        empty_managed = managed_request()
        empty_managed["workspace_id"] = ""
        missing = managed_request()
        del missing["checkpoint"]
        null_selection = managed_request()
        null_selection["checkpoint"] = None
        removal_workspace = removal_request(GO_CHECKPOINT, "f" * 64)
        removal_workspace["workspace_id"] = "3" * 32
        removal_task = removal_request(GO_CHECKPOINT, "f" * 64)
        object_at(removal_task, "subject")["kind"] = "task"
        removal_selection = removal_request(GO_CHECKPOINT, "f" * 64)
        removal_selection["checkpoint"] = {"kind": "managed"}
        cases = {
            "ordinary with workspace": managed_with_workspace,
            "managed foreign workspace": foreign_managed,
            "managed empty workspace": empty_managed,
            "missing selection": missing,
            "null selection": null_selection,
            "unknown selector": ordinary(kind="detached"),
            "unknown selection field": ordinary(extra=True),
            "unclean cwd": ordinary(cwd="/repo/../sub"),
            "relative cwd": ordinary(cwd="repo/sub"),
            "empty cwd": ordinary(cwd=""),
            "null identity": ordinary(cwd_identity=None),
            "zero inode": ordinary(cwd_identity={"device": 1, "inode": 0}),
            "boolean device": ordinary(cwd_identity={"device": True, "inode": 3}),
            "overflow inode": ordinary(cwd_identity={"device": 1, "inode": 1 << 64}),
            "identity extra": ordinary(cwd_identity={"device": 1, "inode": 3, "x": 1}),
            "managed with cwd": {**managed_request(), "checkpoint": {"kind": "managed", "cwd": "/repo"}},
            "managed empty cwd": {**managed_request(), "checkpoint": {"kind": "managed", "cwd": ""}},
            "removal workspace": removal_workspace,
            "removal task subject": removal_task,
            "removal selection": removal_selection,
        }
        for name, request in cases.items():
            with self.subTest(name), self.assertRaises(AcceptanceFailure):
                request_bytes(request)

    def test_candidates_and_receipts_match_go_bytes(self) -> None:
        ordinary = ordinary_request()
        ordinary_digest = sha(request_bytes(ordinary))
        managed = managed_request()
        managed_digest = sha(request_bytes(managed))
        ordinary_candidate = candidate(ordinary, ordinary_digest, ordinary_target())
        encoded = records.canonical_checkpoint_candidate_bytes(
            ordinary_candidate, ordinary, ordinary_digest, "candidate")
        self.assertEqual(sha(encoded), GO_DIGESTS["candidate-ordinary"])
        self.assertIn(b"\\u003c\\u0026\\u003e", encoded)
        self.assertEqual(sha(records.canonical_checkpoint_candidate_bytes(
            candidate(managed, managed_digest, managed_target()), managed, managed_digest,
            "candidate")), GO_DIGESTS["candidate-managed"])
        receipt = checkpointed_receipt(ordinary_candidate, "f" * 64, "0" * 64)
        self.assertEqual(sha(records.canonical_checkpoint_receipt_bytes(
            receipt, ordinary, ordinary_digest, "receipt")), GO_DIGESTS["receipt-checkpointed"])
        unavailable = {
            "lifetime_closure": "unregistered-recovered", "schema_version": 1,
            "operation_id": GO_CHECKPOINT, "request_sha256": ordinary_digest,
            "status": "unavailable", "reason_code": "checkpoint_not_launched",
            "worker_wait_sha256": "0" * 64,
        }
        self.assertEqual(sha(records.canonical_checkpoint_receipt_bytes(
            unavailable, ordinary, ordinary_digest, "receipt")), GO_DIGESTS["receipt-unavailable"])

    def test_removal_records_match_go_bytes(self) -> None:
        ordinary_digest = sha(request_bytes(ordinary_request()))
        removal_digest = sha(request_bytes(removal_request(GO_CHECKPOINT, ordinary_digest)))
        reference = attempt(GO_CHECKPOINT, 1, GO_REMOVAL, removal_digest)
        self.assertEqual(sha(records.canonical_checkpoint_removal_reference_bytes(
            reference, GO_CHECKPOINT, 1, "attempt")), GO_DIGESTS["removal-attempt"])
        removed = {"schema_version": 1, "attempt": reference, "status": "removed",
                   "termination_sha256": "f" * 64, "worker_wait_sha256": "0" * 64}
        self.assertEqual(sha(records.canonical_checkpoint_removal_receipt_bytes(
            removed, reference, "receipt")), GO_DIGESTS["removal-receipt-removed"])
        failed = {"lifetime_closure": "legacy-previous-boot", "schema_version": 1,
                  "attempt": reference, "status": "unavailable",
                  "reason_code": "checkpoint_removal_result_unavailable",
                  "termination_sha256": "f" * 64}
        self.assertEqual(sha(records.canonical_checkpoint_removal_receipt_bytes(
            failed, reference, "receipt")), GO_DIGESTS["removal-receipt-unavailable"])
        for name, change in {
                "foreign attempt": {"attempt": {**reference, "operation_id": "b" * 32}},
                "other sequence": {"attempt": {**reference, "sequence": 2}},
                "success with reason": {"reason_code": "checkpoint_removal_failed"},
                "recovered success": {"lifetime_closure": "unregistered-recovered",
                                      "termination_sha256": None},
                "success without wait": {"worker_wait_sha256": None},
                "unknown status": {"status": "deleted"},
        }.items():
            invalid = {**removed, **change}
            invalid = {key: value for key, value in invalid.items() if value is not None}
            with self.subTest(name), self.assertRaises(AcceptanceFailure):
                records.canonical_checkpoint_removal_receipt_bytes(invalid, reference, "receipt")

    def test_candidate_refuses_foreign_or_corrupt_shapes(self) -> None:
        request = ordinary_request()
        digest = sha(request_bytes(request))
        valid = candidate(request, digest, ordinary_target())

        def changed(path: tuple[str, ...], value: object) -> dict[str, object]:
            result = deepcopy(valid)
            owner = object_at(result, *path[:-1])
            if value is KeyError:
                del owner[path[-1]]
            else:
                owner[path[-1]] = value
            return result

        cases = {
            "foreign request digest": changed(("request_sha256",), "f" * 64),
            "foreign operation": changed(("operation_id",), "9" * 32),
            "foreign ref": changed(("snapshot_ref",), f"refs/delegate/{GO_ROOT}/checkpoints/{'9' * 32}"),
            "workspace ref": changed(("snapshot_ref",), f"refs/delegate/{GO_ROOT}/workspaces/{GO_CHECKPOINT}"),
            "short oid": changed(("tree_oid",), "c" * 39),
            "sha256 width": changed(("commit_oid",), "d" * 64),
            "index digest": changed(("index_sha256",), "E" * 64),
            "unknown field": changed(("extra",), 1),
            "null target": changed(("target",), None),
            "unpinned common dir": changed(("target", "source", "CommonDirInode"), KeyError),
            "zero device present": changed(("target", "source", "CommonDirDevice"), 0),
            "missing Dirty": changed(("target", "source", "Dirty"), KeyError),
            "escaping relative cwd": changed(("target", "source", "RelativeCwd"), "../sub"),
            "ordinary cwd mismatch": changed(("target", "source", "RelativeCwd"), "other"),
            "ordinary admin mismatch": changed(("target", "admin_dir"), "/repo/.git/worktrees/x"),
            "payload tree": changed(("commit_payload",), commit_payload(
                GO_CHECKPOINT, digest, tree="9" * 40)),
            "payload request": changed(("commit_payload",), commit_payload(GO_CHECKPOINT, "f" * 64)),
            "payload extra trailer": changed(("commit_payload",), commit_payload(
                GO_CHECKPOINT, digest, message="Delegate-Checkpoint-Note: x")),
            "payload non-ascii": changed(("commit_payload",), commit_payload(
                GO_CHECKPOINT, digest, message="café")),
            "payload bound": changed(("commit_payload",), commit_payload(
                GO_CHECKPOINT, digest, message="x" * 4096)),
        }
        for name, value in cases.items():
            with self.subTest(name), self.assertRaises(AcceptanceFailure):
                records.canonical_checkpoint_candidate_bytes(value, request, digest, "candidate")
        managed = managed_request()
        managed_digest = sha(request_bytes(managed))
        disguised = candidate(managed, managed_digest, managed_target())
        object_at(disguised, "target")["checkout_root"] = "/source"
        with self.assertRaises(AcceptanceFailure):
            records.canonical_checkpoint_candidate_bytes(disguised, managed, managed_digest, "candidate")
        with self.assertRaises(AcceptanceFailure):
            records.canonical_checkpoint_candidate_bytes(
                valid, go_request("capture"), digest, "candidate")

    def test_receipt_refuses_success_without_native_encoding(self) -> None:
        request = ordinary_request()
        digest = sha(request_bytes(request))
        valid = checkpointed_receipt(candidate(request, digest, ordinary_target()), "f" * 64, "0" * 64)
        cases = {
            "recovered kind": {**valid, "lifetime_closure": "unregistered-recovered"},
            "registered kind": {**valid, "lifetime_closure": "registered-native"},
            "empty kind": {**valid, "lifetime_closure": ""},
            "no wait": {key: value for key, value in valid.items() if key != "worker_wait_sha256"},
            "unlaunched": {**valid, "unlaunched_sha256": "1" * 64},
            "reason": {**valid, "reason_code": "checkpoint_failed"},
            "null candidate": {**valid, "candidate": None},
            "missing candidate": {key: value for key, value in valid.items() if key != "candidate"},
            "null reason": {**valid, "reason_code": None},
            "unavailable with candidate": {**valid, "status": "unavailable",
                                           "reason_code": "checkpoint_failed"},
            "not launched after run": {**{key: value for key, value in valid.items()
                                          if key != "candidate"},
                                       "status": "unavailable",
                                       "reason_code": "checkpoint_not_launched"},
        }
        for name, value in cases.items():
            with self.subTest(name), self.assertRaises(AcceptanceFailure):
                records.canonical_checkpoint_receipt_bytes(value, request, digest, "receipt")

    def test_removal_names_parse_exactly(self) -> None:
        self.assertEqual(records.checkpoint_removal_record("removal-attempt-00000000000000000001.json"),
                         ("attempt", 1))
        self.assertEqual(records.checkpoint_removal_record("removal-receipt-18446744073709551615.json"),
                         ("receipt", (1 << 64) - 1))
        self.assertIsNone(records.checkpoint_removal_record("request.json"))
        for name in ("removal-attempt-1.json", "removal-attempt-00000000000000000000.json",
                     "removal-attempt-18446744073709551616.json",
                     "removal-attempt-0000000000000000000x.json",
                     "removal-attempt-00000000000000000001.jso",
                     "removal-attempt-0000000000000000000¹.json",
                     "removal-other-00000000000000000001.json", "removal-"):
            with self.subTest(name), self.assertRaises(AcceptanceFailure):
                records.checkpoint_removal_record(name)


if __name__ == "__main__":
    unittest.main()
