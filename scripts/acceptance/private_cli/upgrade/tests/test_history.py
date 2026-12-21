"""Historical task preservation and write-once closure memo evidence."""

import hashlib
from pathlib import Path
import tempfile
import unittest
from scripts.acceptance.evidence.files import read_json
from scripts.acceptance.evidence.files import write_json
from scripts.acceptance.evidence.files import write_bytes
from scripts.acceptance.tasks import publication
from scripts.acceptance.private_cli.upgrade import history as upgrade_history


ROOT_ID = "a" * 32


PREPARED = ("brief.md", "task.json", "meta.json")


LIFETIME = ("lifetime/intent.json", "lifetime/registration.json", "lifetime/worker.json",
            "lifetime/worker-wait.json", "lifetime/terminated.json")


class ClosureMemoHistoryTests(unittest.TestCase):
    """Each closure memo version is derived, write-once acceleration, never history."""

    def setUp(self):
        temporary = tempfile.TemporaryDirectory(prefix="delegate-closure-memo-")
        self.addCleanup(temporary.cleanup)
        self.task = Path(temporary.name) / ("b" * 32)
        (self.task / "lifetime").mkdir(parents=True)
        write_json(self.task / "task.json", {"root_id": ROOT_ID, "task_id": self.task.name})
        write_json(self.task / "meta.json", {"root_id": ROOT_ID})
        write_bytes(self.task / "brief.md", b"brief\n")
        for name in LIFETIME:
            write_json(self.task / name, {"record": name})
        self.ledger = upgrade_history.ClosureMemoLedger()

    def _digest(self, name: str) -> str:
        return hashlib.sha256((self.task / name).read_bytes()).hexdigest()

    def _record(self, version: int) -> dict[str, object]:
        """A memo Go's closureMemo.validate accepts for the fixture task."""
        names = sorted((*PREPARED, *LIFETIME))
        return {
            "schema_version": version, "root_id": ROOT_ID, "task_id": self.task.name,
            "kind": "registered-native",
            "reference": "lifetime/worker-wait.json",
            "reference_sha256": self._digest("lifetime/worker-wait.json"),
            "records": [{"name": name, "sha256": self._digest(name)} for name in names],
            "absent": ["provider.start", "submit.json"],
        }

    def _memo(self, version: int, record: dict[str, object] | None = None) -> Path:
        path = self.task / "lifetime" / f"closure-verified.v{version}.json"
        write_json(path, self._record(version) if record is None else record, replace=True)
        return path

    def _check(self, history: dict[str, dict[str, object]]) -> None:
        upgrade_history.require_committed_history(self.task, history, self.ledger, "history")

    def test_upgrade_may_add_its_memo_beside_an_earlier_version(self):
        self._memo(1)
        history = publication.snapshot(self.task)
        self._check(history)
        self._memo(2)

        self._check(history)

    def test_earlier_memo_must_not_be_rewritten(self):
        memo = self._memo(1)
        history = publication.snapshot(self.task)
        record = read_json(memo)
        record["kind"] = "registered-recovered"
        write_json(memo, record, replace=True)

        with self.assertRaisesRegex(RuntimeError, "closure memo rewritten"):
            self._check(history)

    def test_memo_first_seen_at_a_later_stage_is_write_once(self):
        history = publication.snapshot(self.task)
        self._check(history)
        memo = self._memo(2)
        self._check(history)
        for change in ("rewrite", "delete"):
            with self.subTest(change=change):
                if change == "rewrite":
                    record = read_json(memo)
                    record["kind"] = "registered-recovered"
                    write_json(memo, record, replace=True)
                else:
                    memo.unlink()

                with self.assertRaisesRegex(RuntimeError, "closure memo rewritten"):
                    self._check(history)
                self._memo(2)

    def test_memo_schema_must_match_its_name(self):
        for schema_version in (1, 2.0, True):
            with self.subTest(schema_version=schema_version):
                history = publication.snapshot(self.task)
                record = self._record(2)
                record["schema_version"] = schema_version
                memo = self._memo(2, record)

                with self.assertRaisesRegex(RuntimeError, "names another task or version"):
                    upgrade_history.require_committed_history(self.task, history, upgrade_history.ClosureMemoLedger(), "history")
                memo.unlink()

    def test_memo_version_beyond_go_int_is_refused(self):
        # A name and schema version past int64 match each other, but Go could
        # never have decoded, let alone written, that memo.
        version = 2 ** 63
        history = publication.snapshot(self.task)
        record = self._record(2)
        record["schema_version"] = version
        memo = self._memo(version, record)

        with self.assertRaisesRegex(RuntimeError, "names another task or version"):
            upgrade_history.require_committed_history(self.task, history, upgrade_history.ClosureMemoLedger(), "history")
        memo.unlink()

    def test_invalid_memo_shapes_are_refused(self):
        def edit(change):
            def apply(record):
                change(record)
                return record
            return apply

        def drop_record(name):
            return lambda record: record.update(
                records=[entry for entry in record["records"] if entry["name"] != name])

        cases = {
            "missing field": (edit(lambda record: record.pop("absent")), "fields are invalid"),
            "unknown field": (edit(lambda record: record.update(extra=1)), "fields are invalid"),
            "null absent": (edit(lambda record: record.update(absent=None)), "absences are invalid"),
            "other root": (edit(lambda record: record.update(root_id="c" * 32)), "names another task"),
            "other task": (edit(lambda record: record.update(task_id="c" * 32)), "names another task"),
            "never-started kind": (edit(lambda record: record.update(kind="never-started")), "names another task"),
            "list kind": (edit(lambda record: record.update(kind=[])), "names another task"),
            "object kind": (edit(lambda record: record.update(kind={})), "names another task"),
            "uppercase reference digest": (
                edit(lambda record: record.update(reference_sha256=record["reference_sha256"].upper())),
                "reference is invalid"),
            "empty records": (edit(lambda record: record.update(records=[])), "record count or shape"),
            "too many records": (
                edit(lambda record: record.update(
                    records=record["records"][:1] * (upgrade_history.CLOSURE_MEMO_MAX_RECORDS + 1))),
                "record count or shape"),
            "record extra key": (
                edit(lambda record: record["records"][0].update(extra="x")), "record count or shape"),
            "unsorted records": (
                edit(lambda record: record["records"].reverse()), "records are invalid"),
            "duplicate records": (
                edit(lambda record: record["records"].insert(0, dict(record["records"][0]))), "records are invalid"),
            "unbindable record": (
                edit(lambda record: record["records"].append({"name": "provider.exit", "sha256": "0" * 64})),
                "records are invalid"),
            "nested lifetime record": (
                edit(lambda record: record["records"].append(
                    {"name": "lifetime/x/worker.json", "sha256": "0" * 64})),
                "records are invalid"),
            "invalid record digest": (
                edit(lambda record: record["records"][0].update(sha256="0" * 63)), "records are invalid"),
            "unbound reference": (
                edit(lambda record: record.update(reference="lifetime/intent.json")), "reference is not bound"),
            "reference digest mismatch": (
                edit(lambda record: record.update(reference_sha256="0" * 64)), "reference is not bound"),
            "unsorted absences": (
                edit(lambda record: record["absent"].reverse()), "absences are invalid"),
            "unbindable absence": (
                edit(lambda record: record.update(absent=["provider.start", "submit.json", "zz"])),
                "absences are invalid"),
            "absence also bound": (
                edit(lambda record: record.update(absent=["brief.md", "provider.start", "submit.json"])),
                "absences are invalid"),
            "uncovered mandatory record": (edit(drop_record("meta.json")), "does not cover"),
            "uncovered optional record": (
                edit(lambda record: record.update(absent=["submit.json"])), "does not cover"),
            "uncovered lifetime record": (edit(drop_record("lifetime/worker.json")), "does not cover"),
        }
        for label, (change, reason) in cases.items():
            with self.subTest(case=label):
                history = publication.snapshot(self.task)
                memo = self._memo(2, change(self._record(2)))
                self.addCleanup(memo.unlink, missing_ok=True)

                with self.assertRaisesRegex(RuntimeError, reason):
                    upgrade_history.require_committed_history(self.task, history, upgrade_history.ClosureMemoLedger(), "history")
                memo.unlink()

    def test_memo_may_bind_launch_records(self):
        write_json(self.task / "lifetime" / "00000000000000000001.launch.json", {"record": "launch"})
        history = publication.snapshot(self.task)
        record = self._record(2)
        names = sorted((*PREPARED, *LIFETIME, "lifetime/00000000000000000001.launch.json"))
        record["records"] = [{"name": name, "sha256": self._digest(name)} for name in names]
        self._memo(2, record)

        self._check(history)


if __name__ == "__main__":
    unittest.main()
