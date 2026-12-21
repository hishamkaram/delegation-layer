"""Fresh task evidence and its consumers across turns."""

from __future__ import annotations
from copy import deepcopy
import hashlib
import json
from pathlib import Path
import tempfile
import unittest
from scripts.acceptance.testing.record_fixtures import array_at
from scripts.acceptance.testing.record_fixtures import object_at
from unittest import mock
import scripts.acceptance.workspaces.scenarios.lineage as lineage
import scripts.acceptance.workspaces.scenarios.lifecycle as lifecycle
import scripts.acceptance.workspaces.scenarios.workspace_operations as scenario_workspace_operations
from scripts.acceptance.workspaces.scenarios.context import WorkspaceContext
from scripts.acceptance.workspaces.tests.ancestry import BASE_OID
from scripts.acceptance.workspaces.tests.ancestry import CHILD_ID
from scripts.acceptance.workspaces.tests.ancestry import FIRST_OPERATION
from scripts.acceptance.workspaces.tests.ancestry import PARENT_ID
from scripts.acceptance.workspaces.tests.ancestry import ROOT_ID
from scripts.acceptance.workspaces.tests.ancestry import SECOND_OPERATION
from scripts.acceptance.workspaces.tests.ancestry import _capture_evidence
from scripts.acceptance.workspaces.tests.ancestry import _task_fixture
from scripts.acceptance.workspaces.tests.ancestry import _write_capture


class FreshTaskTurnTests(unittest.TestCase):
    def setUp(self):
        directory = tempfile.TemporaryDirectory()
        self.addCleanup(directory.cleanup)
        self.state = Path(directory.name)
        (self.state / "root.json").write_text(json.dumps({"root_id": ROOT_ID}))
        self.capture = _write_capture(self.state, FIRST_OPERATION, CHILD_ID, "6" * 40)
        self.context = mock.Mock(spec=WorkspaceContext)
        self.context.state, self.context.source = self.state, self.state / "source"
        self.task = {"task_id": CHILD_ID, "root_id": ROOT_ID,
                     "workspace": {"id": CHILD_ID, "reservation": 17}}
        self.task_path = self.state / "tasks" / CHILD_ID / "task.json"
        self.task_path.parent.mkdir(parents=True)
        self._write_task(self.task)
        self.reference = ("refs/delegate/" + ROOT_ID + "/workspaces/" + CHILD_ID
                          + "/baselines/00000000000000000017")
        self.turn = {"status": "observed", "baseline_ref": self.reference,
                     "start_tree_oid": "7" * 40, "content": "changed",
                     "head": "unchanged", "index": "changed"}
        object_at(self.capture, "candidate")["turn"] = self.turn
        self._artifact("turn-diff.patch", b"diff --git a/new b/new\n")
        self._artifact("turn-name-status.z", b"A\x00" + lineage.REUSED_FILE.encode() + b"\x00")

    def _write_task(self, record):
        self.task_path.write_text(json.dumps(record))

    def _artifact(self, name, data):
        root = self.state / "workspace-operations" / FIRST_OPERATION / "artifacts"
        (root / name).write_bytes(data)
        self.capture["artifacts"] = [item for item in array_at(self.capture, "artifacts") if object_at(item)["name"] != name]
        array_at(self.capture, "artifacts").append({"name": name, "length": len(data),
                                           "sha256": hashlib.sha256(data).hexdigest()})

    def _verify(self, capture=None):
        with mock.patch.object(scenario_workspace_operations, "_git_ok",
                               return_value=b"7" * 40 + b"\n") as git:
            evidence = scenario_workspace_operations.verify_task_turn(
                self.context, self.capture if capture is None else capture, task_id=CHILD_ID,
                expected_files=frozenset({lineage.REUSED_FILE}),
                forbidden_files=frozenset({lineage.FIXTURE_FILE}))
        return evidence, git

    def test_fresh_turn_binds_the_real_reservation_and_supervised_tree_lookup(self):
        evidence, git = self._verify()
        self.assertEqual(evidence["turn"], self.turn)
        git.assert_called_once_with(
            self.context, ["-C", str(self.context.source), "rev-parse", "--verify",
                           self.reference + "^{tree}"],
            self.context.source, label="turn-baseline-tree")

    def test_missing_and_unavailable_turns_remain_generic_but_fail_fresh_acceptance(self):
        for turn in (None, {"status": "unavailable", "reason_code": "baseline_unavailable"}):
            capture = deepcopy(self.capture)
            object_at(capture, "candidate")["turn"] = turn
            capture["artifacts"] = array_at(capture, "artifacts")[:2]
            with self.subTest(turn=turn):
                lineage.verify_capture_receipt(self.state, capture)
                with self.assertRaisesRegex(RuntimeError, "not observed"):
                    self._verify(capture)

    def test_observation_fields_and_reason_are_required(self):
        cases = {"status": "unavailable", "reason_code": "baseline_unavailable",
                 "content": "", "head": "unknown", "index": None}
        for field, value in cases.items():
            capture = deepcopy(self.capture)
            object_at(capture, "candidate", "turn")[field] = value
            with self.subTest(field=field), self.assertRaises(RuntimeError):
                self._verify(capture)

    def test_task_subject_kind_id_and_receipt_must_match(self):
        for subject in ({"kind": "operation", "id": CHILD_ID},
                        {"kind": "task", "id": PARENT_ID}):
            capture = deepcopy(self.capture)
            object_at(capture, "candidate", "subject").update(subject)
            object_at(capture, "subject").update(subject)
            with self.subTest(subject), self.assertRaisesRegex(RuntimeError, "exact task subject"):
                self._verify(capture)
        capture = deepcopy(self.capture)
        object_at(capture, "subject")["id"] = PARENT_ID
        with self.assertRaisesRegex(RuntimeError, "exact task subject"):
            self._verify(capture)

    def test_task_root_workspace_and_reservation_are_authoritative(self):
        records = [
            {**self.task, "root_id": "f" * 32}, {**self.task, "task_id": PARENT_ID},
            {**self.task, "workspace": None},
            {**self.task, "workspace": {"id": PARENT_ID, "reservation": 17}},
        ]
        for sequence in (None, False, 0, -1, "17", 2**64, 18):
            records.append({**self.task, "workspace": {"id": CHILD_ID, "reservation": sequence}})
        for record in records:
            self._write_task(record)
            with self.subTest(record), self.assertRaises(RuntimeError):
                self._verify()
        self.task_path.unlink()
        with self.assertRaisesRegex(RuntimeError, "task request record is absent"):
            self._verify()

    def test_baseline_ref_cannot_be_missing_or_name_another_root_workspace_or_reservation(self):
        for reference in (None, "refs/heads/main", self.reference[:-2] + "18",
                          self.reference.replace(ROOT_ID, "f" * 32),
                          self.reference.replace(CHILD_ID, PARENT_ID),
                          self.reference.rstrip("17") + "17/extra"):
            capture = deepcopy(self.capture)
            object_at(capture, "candidate", "turn")["baseline_ref"] = reference
            with self.subTest(reference), self.assertRaisesRegex(RuntimeError, "task reservation"):
                self._verify(capture)

    def test_start_tree_must_be_valid_and_match_the_pinned_tree(self):
        for tree in (None, "", "bad-oid", "8" * 40):
            capture = deepcopy(self.capture)
            object_at(capture, "candidate", "turn")["start_tree_oid"] = tree
            with self.subTest(tree), self.assertRaisesRegex(RuntimeError, "start tree"):
                self._verify(capture)
        with mock.patch.object(scenario_workspace_operations, "_git_ok", side_effect=RuntimeError("missing ref")):
            with self.assertRaisesRegex(RuntimeError, "missing ref"):
                scenario_workspace_operations.verify_task_turn(
                    self.context, self.capture, task_id=CHILD_ID, expected_files=frozenset())

    def test_turn_artifacts_must_be_present_complete_and_match_their_hashed_bytes(self):
        for name in ("turn-diff.patch", "turn-name-status.z"):
            capture = deepcopy(self.capture)
            capture["artifacts"] = [item for item in array_at(capture, "artifacts") if object_at(item)["name"] != name]
            with self.subTest(name=name, fault="missing"), self.assertRaisesRegex(RuntimeError, "turn artifacts"):
                self._verify(capture)
            array_at(capture, "artifacts").append({"name": name, "omitted": "limit", "length": 0})
            with self.subTest(name=name, fault="omitted"), self.assertRaisesRegex(RuntimeError, "were omitted"):
                self._verify(capture)
            capture = deepcopy(self.capture)
            artifact = object_at(next(item for item in array_at(capture, "artifacts") if object_at(item)["name"] == name))
            length = artifact["length"]
            if type(length) is not int:
                self.fail("fixture artifact length is not an integer")
            for field, value in (("sha256", "0" * 64), ("length", length + 1)):
                corrupt = deepcopy(capture)
                object_at(next(item for item in array_at(corrupt, "artifacts") if object_at(item)["name"] == name))[field] = value
                with self.subTest(name=name, fault=field), self.assertRaisesRegex(RuntimeError, "artifact digest"):
                    self._verify(corrupt)

    def test_expected_files_and_previous_turn_exclusion_are_checked_on_turn_bytes(self):
        for data, message in (
            (b"A\x00other.txt\x00", "omitted expected files"),
            (b"", "omitted expected files"),
            (b"A\x00" + lineage.REUSED_FILE.encode() + b"\x00A\x00"
             + lineage.FIXTURE_FILE.encode() + b"\x00", "forbidden previous-turn"),
        ):
            self._artifact("turn-name-status.z", data)
            with self.subTest(data), self.assertRaisesRegex(RuntimeError, message):
                self._verify()

    def test_name_status_is_nul_safe_and_malformed_pairs_fail(self):
        self._artifact("turn-name-status.z", b"A\x00" + lineage.REUSED_FILE.encode()
                       + b"\x00M\x00odd\n\t\xff.txt\x00")
        self._verify()
        for data in (b"A\x00path", b"A\x00", b"A\x00\x00", b"?\x00x\x00",
                     b"R100\x00a\x00b\x00", b"A\x00a\x00M\x00a\x00"):
            self._artifact("turn-name-status.z", data)
            with self.subTest(data), self.assertRaisesRegex(RuntimeError, "turn name-status"):
                self._verify()

    def test_files_cannot_be_reported_with_unchanged_content(self):
        self.turn["content"] = "unchanged"
        with self.assertRaisesRegex(RuntimeError, "files require changed content"):
            self._verify()

    def test_operation_capture_keeps_its_generic_historical_contract(self):
        for turn in (None, {"status": "unavailable"}):
            capture = deepcopy(self.capture)
            object_at(capture, "candidate", "subject")["kind"] = "operation"
            object_at(capture, "subject")["kind"] = "operation"
            object_at(capture, "candidate")["turn"] = turn
            capture["artifacts"] = array_at(capture, "artifacts")[:2]
            evidence = lineage.verify_capture_receipt(self.state, capture)
            self.assertEqual(object_at(evidence, "subject")["kind"], "operation")


class FreshTurnConsumerTests(unittest.TestCase):
    def test_parent_fresh_turn_gate_precedes_reuse_release_and_forget(self):
        context = mock.Mock(spec=WorkspaceContext)
        context.state, context.brief_success = Path("/state"), Path("/brief")
        task = {"task_id": CHILD_ID, "root_id": ROOT_ID, "workspace_id": CHILD_ID}
        capture = {"status": "captured"}
        evidence = {"snapshot_ref": "ref", "turn": {"status": "observed"}}
        for error in (None, RuntimeError("fresh turn baseline mismatch")):
            verify = mock.Mock(return_value=evidence, side_effect=error)
            roundtrip, release, forget = mock.Mock(), mock.Mock(), mock.Mock()
            with (
                self.subTest(error=error),
                mock.patch.multiple(
                    lifecycle, _dispatch=mock.Mock(return_value=task),
                    _adopt_workspace_container=mock.Mock(), _await_task=mock.Mock(return_value={}),
                    _collect_task=mock.Mock(), _wait_capture=mock.Mock(return_value=({}, capture)),
                    read_json=mock.Mock(return_value={"verdict": "committed"}),
                    _prove_lifetimes_closed=mock.Mock(return_value={"closed": True}),
                    _provider_session=mock.Mock(return_value={}), _capture_roundtrip=roundtrip,
                    verify_task_turn=verify, _release_and_forget=release, _forget_workspace=forget,
                ),
            ):
                if error is None:
                    parent = lifecycle._run_first_success(context)
                    self.assertIs(parent.capture_evidence, evidence)
                    roundtrip.assert_called_once_with(context, capture)
                else:
                    with self.assertRaisesRegex(RuntimeError, "fresh turn baseline mismatch") as raised:
                        lifecycle._run_success(context)
                    self.assertIs(raised.exception, error)
                    roundtrip.assert_not_called()
            verify.assert_called_once_with(context, capture, task_id=CHILD_ID,
                                           expected_files=frozenset({lineage.FIXTURE_FILE}))
            release.assert_not_called()
            forget.assert_not_called()

    def test_settlement_rejects_missing_or_unavailable_turn_before_patch_roundtrip(self):
        with tempfile.TemporaryDirectory() as temporary:
            state = Path(temporary)
            context = mock.Mock(spec=WorkspaceContext)
            context.state = state
            task = _task_fixture(CHILD_ID)
            directory = state / "tasks" / CHILD_ID
            directory.mkdir(parents=True)
            (directory / "outcome.json").write_text(json.dumps({"verdict": "committed"}))
            capture = _write_capture(state, FIRST_OPERATION, CHILD_ID, "6" * 40)
            for turn in (None, {"status": "unavailable", "reason_code": "baseline_unavailable"}):
                object_at(capture, "candidate")["turn"] = turn
                with (
                    self.subTest(turn=turn),
                    mock.patch.object(lineage, "_await_task", return_value={}),
                    mock.patch.object(lineage, "_wait_capture", return_value=({}, capture)),
                    mock.patch.object(lineage, "_prove_lifetimes_closed", return_value={"closed": True}),
                    mock.patch.object(lineage, "_provider_session", return_value={}),
                    mock.patch.object(lineage, "_capture_roundtrip") as roundtrip,
                ):
                    with self.assertRaisesRegex(RuntimeError, "not observed"):
                        lineage._settle_turn(context, task, label="child",
                                             expected_files=frozenset({lineage.FIXTURE_FILE}))
                    roundtrip.assert_not_called()

    def test_first_child_requires_the_fixture_edit(self):
        context = mock.Mock(spec=WorkspaceContext)
        context.brief_success = Path("/brief-success.md")
        context.container_token.directory = Path("/c")
        task = _task_fixture(CHILD_ID)
        parent = lineage.CheckoutFacts(PARENT_ID, "/c/parent", BASE_OID, "refs/delegate/parent/base")
        workspace: dict[str, object] = {"workspace": {"id": CHILD_ID, "path": "/c/child", "base_oid": BASE_OID,
                                    "base_ref": "refs/delegate/child/base"}}
        first = lineage.TurnEvidence(task=task, workspace=workspace, capture=_capture_evidence(FIRST_OPERATION), session={}, turn={})
        with (
            mock.patch.object(lineage, "_dispatch", return_value=task),
            mock.patch.object(lineage, "_adopt_workspace_container"),
            mock.patch.object(lineage, "_settle_turn", return_value=first) as settle,
            mock.patch.object(lineage, "_verify_ref", return_value=0),
        ):
            lineage._run_child_first_turn(context, {}, parent)
        settle.assert_called_once_with(context, task, label="lineage-child-first-capture",
                                       expected_files=frozenset({lineage.FIXTURE_FILE}))

    def test_second_child_requires_reuse_and_excludes_the_previous_fixture_edit(self):
        context = mock.Mock(spec=WorkspaceContext)
        context.waiter_directory = Path("/fixture-waiters")
        first = lineage.TurnEvidence(task=_task_fixture(CHILD_ID), workspace={}, capture=_capture_evidence(FIRST_OPERATION),
                                     session={}, turn={})
        task = _task_fixture(CHILD_ID)
        second = lineage.TurnEvidence(task=task, workspace={}, session={}, turn={},
                                      capture=_capture_evidence(SECOND_OPERATION))
        child = lineage.CheckoutFacts(CHILD_ID, "/c/child", BASE_OID, "refs/delegate/child/base")
        record: dict[str, object] = {"completed_stages": []}
        with (
            mock.patch.object(lineage, "_start_held_turn", return_value=task),
            mock.patch.object(lineage, "_observe_task", return_value={}),
            mock.patch.object(lineage, "_release_parent", return_value={}),
            mock.patch.object(lineage, "_settle_turn", return_value=second) as settle,
            mock.patch.object(lineage.private_cli_leases, "require_empty_fixture_waiters"),
        ):
            lineage._run_second_turn(context, record, mock.Mock(), child, first, child)
        settle.assert_called_once_with(
            context, task, label="lineage-child-second-capture",
            expected_files=frozenset({lineage.REUSED_FILE}),
            forbidden_files=frozenset({lineage.FIXTURE_FILE}))


if __name__ == "__main__":
    unittest.main()
