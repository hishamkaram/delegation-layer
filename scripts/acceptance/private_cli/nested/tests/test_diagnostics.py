"""A failed nested collection carries bounded closure attribution and nothing private."""

import json
import os
from pathlib import Path
import re
import tempfile
import unittest
from unittest.mock import patch

from scripts.acceptance.evidence.limits import MAX_CONTROL_BYTES
from scripts.acceptance.private_cli.nested import causes, diagnostics
from scripts.acceptance.private_cli.nested.case import NestedCase
from scripts.acceptance.private_cli.nested.diagnostics import collection_failure_evidence

TASK_ID = "7e72efa05fc74d10986e99dfc645abf9"
ROOT_ID = "6424ca9758bf24970aa9b162a8660692"
CANARY = "nested-diagnostic-canary-91d3"


class CollectionFailureEvidenceTests(unittest.TestCase):
    def setUp(self):
        self.state = Path(self.enterContext(tempfile.TemporaryDirectory())) / "state"
        self.task = self.state / "tasks" / TASK_ID
        (self.task / "lifetime").mkdir(parents=True)
        self._write("meta.json", {"environment": ["TOKEN=" + CANARY]})
        self._write("submit.json", {"task_id": TASK_ID})
        self._write("lifetime/00000000000000000001.launch.json", {"task_id": TASK_ID})
        self._write("supervisor.ref.json", {"root_id": ROOT_ID, "task_id": TASK_ID, "numeric_task_id": 7,
                                            "config_path": "/private/" + CANARY + "/pueue.yml"})
        self._write("lifetime/intent.json", {"root_id": ROOT_ID, "task_id": TASK_ID, "scope_kind": "process-group", "assurance": "cooperative",
                                             "boot_id": CANARY, "scope_plan": "pg:" + CANARY})
        self._write("lifetime/registration.json", {"root_id": ROOT_ID, "task_id": TASK_ID, "scope_kind": "process-group", "assurance": "cooperative"})
        self._write("lifetime/worker.json", {"root_id": ROOT_ID, "task_id": TASK_ID, "pid": 4242, "process_start": CANARY})
        self._write("lifetime/worker-wait.json", {"root_id": ROOT_ID, "task_id": TASK_ID, "result": "exit-error", "exit_code": 1, "child_pid": 4242})
        self._write("lifetime/terminated.json", {"root_id": ROOT_ID, "task_id": TASK_ID, "cause": "recovery", "launch_count": 0, "scope_empty": True})
        secret = self.state / ".supervisor" / "data" / "shared_secret"
        secret.parent.mkdir(parents=True)
        secret.write_text(CANARY)
        logs = self.state / ".supervisor" / "data" / "task_logs"
        logs.mkdir()
        (logs / "7.log").write_bytes(
            b"error: open /private/" + CANARY.encode() + b": lock acquisition busy\n"
            b"2026/12/13 10:03:32 delegate: lifetime worker failed: causes=task.ErrLockBusy,errno:35\n"
            b"2026/12/13 10:03:32 delegate: lifetime worker failed: causes=" + CANARY.encode() + b" free text\n"
            # Free text imitating the format, mid-line and with a path token.
            b"error: x delegate: lifetime worker failed: causes=task.ErrLockBusy\n"
            b"2026/12/13 10:03:33 delegate: lifetime guardian failed: causes=task.ErrLockBusy,/private/demo\n"
            b"2026/12/13 10:03:33 delegate: lifetime guardian failed: causes=unknown:*fs.PathError,omitted:2,io.EOF\n"
            b"2026/12/13 10:03:33 delegate: lifetime guardian stage cleanup failed: causes=task.ErrStageCleanup,errno:5\n"
            # Identifier-shaped invented names are not exported either.
            b"2026/12/13 10:03:34 delegate: lifetime worker failed: causes=task.ErrPrivateCanary91,unknown:*fs.PrivateCanary92\n")

    def _write(self, name, value):
        path = self.task / name
        path.write_text(json.dumps(value))

    def test_runner_that_never_started_is_attributed_without_private_bytes(self):
        evidence = collection_failure_evidence(self.state, ROOT_ID, TASK_ID)

        self.assertEqual(evidence["status"], "observed")
        self.assertEqual(evidence["lifetime"]["worker-wait.json"], {"present": True, "result": "exit-error", "exit_code": 1})
        self.assertEqual(evidence["lifetime"]["terminated.json"],
                         {"present": True, "cause": "recovery", "launch_count": 0, "scope_empty": True})
        self.assertEqual(evidence["lifetime"]["worker.json"], {"present": True})
        self.assertFalse(evidence["entries"]["provider.start"]["present"])
        self.assertFalse(evidence["entries"]["raw/stdout"]["present"])
        self.assertTrue(evidence["entries"]["submit.json"]["present"])
        self.assertEqual(evidence["launch_records"], {"status": "observed", "count": 1})
        self.assertEqual(evidence["supervisor_causes"]["lines"], [
            {"role": "worker", "causes": ["task.ErrLockBusy", "errno:35"]},
            {"role": "guardian", "causes": ["task.ErrLockBusy", "unrecognized"]},
            {"role": "guardian", "causes": ["unknown", "omitted:2", "io.EOF"]},
            {"role": "guardian stage cleanup", "causes": ["task.ErrStageCleanup", "errno:5"]},
            {"role": "worker", "causes": ["unrecognized", "unknown"]},
        ])
        self.assertNotIn(CANARY, json.dumps(evidence))
        self.assertLessEqual(len(json.dumps(evidence)), diagnostics.PROJECTION_LIMIT)

    def test_symlinked_or_oversized_records_are_not_read(self):
        target = self.state / "outside.json"
        target.write_text(json.dumps({"result": CANARY}))
        os.remove(self.task / "lifetime" / "worker-wait.json")
        os.symlink(target, self.task / "lifetime" / "worker-wait.json")
        (self.task / "lifetime" / "terminated.json").write_text(" " * (MAX_CONTROL_BYTES + 1))

        evidence = collection_failure_evidence(self.state, ROOT_ID, TASK_ID)

        self.assertEqual(evidence["lifetime"]["worker-wait.json"]["status"], "unreadable")
        self.assertEqual(evidence["lifetime"]["terminated.json"]["status"], "unreadable")
        self.assertNotIn(CANARY, json.dumps(evidence))

    def test_cause_sentinels_match_the_producer(self):
        source = (Path(__file__).resolve().parents[5] / "internal" / "app" / "lifetimediag" / "causes.go").read_text()
        body = source[source.index("func lifetimeGuardianSentinels()"):]
        body = body[:body.index("\n}\n")]
        self.assertEqual(set(re.findall(r'\{"([A-Za-z.]+)", ', body)), causes.CAUSE_SENTINELS)

    def test_foreign_or_redirected_lifetime_evidence_is_not_attributed(self):
        self._write("lifetime/terminated.json", {"root_id": ROOT_ID, "task_id": "f" * 32, "cause": "budget"})
        evidence = collection_failure_evidence(self.state, ROOT_ID, TASK_ID)
        self.assertEqual(evidence["lifetime"]["terminated.json"], {"present": True, "status": "unreadable", "reason": "task_identity"})

        foreign = self.state / "foreign"
        (self.task / "lifetime").rename(foreign)
        os.symlink(foreign, self.task / "lifetime")
        evidence = collection_failure_evidence(self.state, ROOT_ID, TASK_ID)
        self.assertEqual(evidence["lifetime"]["status"], "unreadable")
        self.assertNotIn("launch_records", evidence)

    def test_task_id_must_be_canonical_before_any_path_use(self):
        self.assertEqual(collection_failure_evidence(self.state, ROOT_ID, "../tasks/" + TASK_ID),
                         {"status": "unavailable", "reason": "identity_invalid"})

    def test_malformed_launch_inventory_is_reported_not_counted(self):
        self._write("lifetime/x.launch.json", {"task_id": TASK_ID})
        evidence = collection_failure_evidence(self.state, ROOT_ID, TASK_ID)
        self.assertEqual(evidence["launch_records"], {"status": "invalid"})

    def test_values_outside_closed_vocabularies_are_dropped(self):
        self._write("lifetime/worker-wait.json", {"root_id": ROOT_ID, "task_id": TASK_ID, "result": CANARY, "exit_code": 10 ** 9, "absence_proof": "exact-worker"})
        self._write("lifetime/terminated.json", {"root_id": ROOT_ID, "task_id": TASK_ID, "cause": "recovery-" + CANARY, "launch_count": "3", "scope_empty": 1})

        evidence = collection_failure_evidence(self.state, ROOT_ID, TASK_ID)

        self.assertEqual(evidence["lifetime"]["worker-wait.json"], {"present": True, "absence_proof": "exact-worker"})
        self.assertEqual(evidence["lifetime"]["terminated.json"], {"present": True})
        self.assertNotIn(CANARY, json.dumps(evidence))

    def test_fifo_records_do_not_block_capture(self):
        os.remove(self.task / "lifetime" / "worker-wait.json")
        os.mkfifo(self.task / "lifetime" / "worker-wait.json")
        log = self.state / ".supervisor" / "data" / "task_logs" / "7.log"
        os.remove(log)
        os.mkfifo(log)

        evidence = collection_failure_evidence(self.state, ROOT_ID, TASK_ID)

        self.assertEqual(evidence["lifetime"]["worker-wait.json"]["status"], "unreadable")
        self.assertEqual(evidence["supervisor_causes"]["reason"], "not-regular")

    def test_supervisor_log_needs_matching_receipt_identity(self):
        self._write("supervisor.ref.json", {"root_id": ROOT_ID, "task_id": "f" * 32, "numeric_task_id": 7})

        evidence = collection_failure_evidence(self.state, ROOT_ID, TASK_ID)

        self.assertEqual(evidence["supervisor_causes"], {"status": "unavailable", "reason": "receipt_identity"})

    def test_capture_fault_is_reported_not_raised(self):
        with patch.object(diagnostics, "_entry", side_effect=PermissionError(CANARY)):
            evidence = collection_failure_evidence(self.state, ROOT_ID, TASK_ID)

        self.assertEqual(evidence, {"status": "unavailable", "task_id": TASK_ID, "reason": "PermissionError"})

    def test_foreign_root_or_ambiguous_records_are_not_attributed(self):
        self._write("lifetime/terminated.json", {"root_id": "f" * 32, "task_id": TASK_ID, "cause": "budget"})
        (self.task / "lifetime" / "worker-wait.json").write_text(
            '{"root_id": "%s", "task_id": "%s", "task_id": "%s", "result": "success"}' % (ROOT_ID, "f" * 32, TASK_ID))
        (self.task / "supervisor.ref.json").write_text(
            '{"root_id": "%s", "task_id": "%s", "numeric_task_id": 3, "numeric_task_id": 7}' % (ROOT_ID, TASK_ID))

        evidence = collection_failure_evidence(self.state, ROOT_ID, TASK_ID)

        self.assertEqual(evidence["lifetime"]["terminated.json"]["reason"], "task_identity")
        self.assertEqual(evidence["lifetime"]["worker-wait.json"]["status"], "unreadable")
        self.assertEqual(evidence["supervisor_causes"], {"status": "unavailable", "reason": "ValueError"})


class NestedCollectFailureTests(unittest.TestCase):
    def test_failed_collect_records_evidence_and_reraises_the_original_failure(self):
        case = NestedCase.__new__(NestedCase)
        case.evidence = {}
        original = RuntimeError("delegate command failed")
        state = Path(self.enterContext(tempfile.TemporaryDirectory()))
        with patch.object(NestedCase, "command", side_effect=original), self.assertRaises(RuntimeError) as raised:
            case.collect(state, {"root_id": ROOT_ID, "task_id": TASK_ID}, "collect-warm-a")

        self.assertIs(raised.exception, original)
        # The task directory never existed: capture reports that, never raises.
        self.assertEqual(case.evidence["failed_collection"],
                         {"status": "unavailable", "task_id": TASK_ID, "reason": "FileNotFoundError"})

if __name__ == "__main__":
    unittest.main()
