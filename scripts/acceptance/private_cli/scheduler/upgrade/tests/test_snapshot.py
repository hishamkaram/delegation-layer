"""Read-only scheduler checkpoints across schema and runtime transitions."""

from dataclasses import replace
from pathlib import Path
import sqlite3
import tempfile
import unittest

from scripts.acceptance.private_cli.scheduler.upgrade import snapshot as upgrade_snapshot


class UpgradeSnapshotTests(unittest.TestCase):
    def test_migration_preserves_exact_rows_but_allows_schema_version_change(self):
        rows = (("schedules", ("schedule_id", "state", "request_json"), (("b" * 32, "paused", b'{"provider":"pi:json"}'),)),
                ("skip_spans", ("reason",), (("paused",),)))
        before = upgrade_snapshot.StoreSnapshot(1, "a" * 32, rows, (("c" * 32, {"outcome": "sealed"}),))
        empty = tuple((name, ("id",), ()) for name in upgrade_snapshot.RELIABILITY_TABLES)
        after = replace(before, version=2, tables=rows + empty)
        upgrade_snapshot.require_preserved(before, after)
        for changed in (replace(after, root_id="f" * 32), replace(after, tables=()), replace(after, tasks=()), replace(after, version=1)):
            with self.subTest(changed=changed), self.assertRaises(RuntimeError):
                upgrade_snapshot.require_preserved(before, changed)
        invented = replace(after, tables=rows + empty[:-1] + ((empty[-1][0], ("id",), (("fabricated",),)),))
        with self.assertRaisesRegex(RuntimeError, "invented"):
            upgrade_snapshot.require_preserved(before, invented)

    def test_schema2_snapshot_preserves_every_reliability_owner_table(self):
        with tempfile.TemporaryDirectory() as directory:
            state = Path(directory).resolve(strict=True)
            (state / ".scheduler").mkdir()
            database = state / ".scheduler/schedules.sqlite"
            with sqlite3.connect(database) as connection:
                connection.execute("PRAGMA user_version=2")
                for name, columns in (("scheduler_metadata", "singleton INTEGER, root_id TEXT"),
                                      ("schedules", "schedule_id TEXT"), ("occurrences", "task_id TEXT"),
                                      ("skip_spans", "schedule_id TEXT,to_unix_nanos INTEGER")):
                    connection.execute("CREATE TABLE " + name + "(" + columns + ")")
                connection.execute("INSERT INTO scheduler_metadata VALUES(1,?)", ("a" * 32,))
                for name in upgrade_snapshot.RELIABILITY_TABLES:
                    key = upgrade_snapshot.TABLE_KEYS[name]
                    connection.execute("CREATE TABLE " + name + "(" + key + " TEXT, value BLOB)")
                    connection.execute("INSERT INTO " + name + " VALUES(?,?)", ("c" * 32, b"owner evidence"))
            before = upgrade_snapshot.snapshot(state, "a" * 32)
            self.assertEqual({name for name, _columns, _rows in before.tables},
                             set(upgrade_snapshot.PRESERVED_TABLES + upgrade_snapshot.RELIABILITY_TABLES))
            for name in upgrade_snapshot.RELIABILITY_TABLES:
                with self.subTest(table=name), sqlite3.connect(database) as connection:
                    connection.execute("UPDATE " + name + " SET value=?", (b"corrupted evidence",))
                    connection.commit()
                    after = upgrade_snapshot.snapshot(state, "a" * 32)
                    with self.assertRaisesRegex(RuntimeError, "upgrade changed"):
                        upgrade_snapshot.require_preserved(before, after)
                    connection.execute("UPDATE " + name + " SET value=?", (b"owner evidence",))

    def test_runtime_oracle_preserves_old_evidence_but_allows_owner_observation_and_cursor(self):
        definition_columns = ("schedule_id", "created_at_unix_nanos", "cron", "timezone", "request_json", "brief",
                              "brief_sha256", "definition_sha256", "state", "cursor_unix_nanos")
        occurrence_columns = ("task_id", "schedule_id", "due_unix_nanos", "armed_at_unix_nanos", "observed_at_unix_nanos",
                              "released_at_unix_nanos", "release_kind", "release_ref")
        definition = ("b" * 32, 1, "* * * * *", "UTC", b"request", b"brief", "digest", "definition", "paused", 1)
        occurrence = ("c" * 32, "b" * 32, 60, 61, 62, None, None, None)
        # Populated controlled facts challenge the subset oracle; the healthy
        # real-release scenario deliberately has no failed-admission attempts.
        reliability = (("schedule_hooks", ("schedule_id", "hook_json"), (("b" * 32, b"hook"),)),
                       ("occurrence_attempts", ("task_id", "attempt_json"), (("c" * 32, b"attempt"),)),
                       ("schedule_holds", ("schedule_id",), ()), ("notification_attempts", ("event_id",), ()),
                       ("schedule_policy", ("schedule_id", "enabled", "max_hold", "source_floor"), (("b" * 32, 1, 120, 1),)),
                       ("occurrence_results", ("task_id", "verdict", "observed_at"),
                        (("c" * 32, "committed", 100), ("d" * 32, "unknown", 101))))
        before = upgrade_snapshot.StoreSnapshot(2, "a" * 32,
            (("schedules", definition_columns, (definition,)), ("occurrences", occurrence_columns, (occurrence,)),
             ("skip_spans", ("id",), (("old skip",),))) + reliability,
            (("c" * 32, {"raw": "original"}),), (("c" * 32, "closed"),))
        tables = (("schedules", definition_columns, (definition[:-1] + (120,),)),
                  ("occurrences", occurrence_columns, (occurrence[:4] + (130, 131, "closed", "evidence"),)), before.tables[2])
        tables += reliability[:-1] + ((reliability[-1][0], reliability[-1][1],
                                      (("c" * 32, "committed", 100), ("d" * 32, "committed", 130))),)
        after = replace(before, tables=tables)
        upgrade_snapshot.require_runtime_preserved(before, after, "b" * 32)
        for corrupted in (replace(after, tasks=(("c" * 32, {"raw": "changed"}),)), replace(after, closure=()),
                          replace(after, tables=(("schedules", definition_columns,
                            (definition[:4] + (b"different request",) + definition[5:],)),) + tables[1:]),
                          replace(after, tables=tables[:1] + (("occurrences", occurrence_columns,
                            (("d" * 32,) + occurrence[1:],)),) + tables[2:])):
            with self.subTest(corrupted=corrupted), self.assertRaises(RuntimeError):
                upgrade_snapshot.require_runtime_preserved(before, corrupted, "b" * 32)
        for name in ("schedule_hooks", "occurrence_attempts", "schedule_policy", "occurrence_results"):
            for drop in (False, True):
                changed = tuple((table, columns, () if drop else (rows[0][:-1] + ("corrupted",),))
                                if table == name else (table, columns, rows) for table, columns, rows in tables)
                with self.subTest(table=name, drop=drop), self.assertRaisesRegex(RuntimeError, "reliability"):
                    upgrade_snapshot.require_runtime_preserved(before, replace(after, tables=changed), "b" * 32)

    def test_snapshot_refuses_wrong_root_and_never_initializes_missing_store(self):
        with tempfile.TemporaryDirectory() as directory:
            state = Path(directory).resolve(strict=True)
            with self.assertRaises(FileNotFoundError):
                upgrade_snapshot.snapshot(state, "a" * 32)
            (state / ".scheduler").mkdir()
            database = state / ".scheduler/schedules.sqlite"
            with sqlite3.connect(database) as connection:
                connection.execute("PRAGMA user_version=1")
                connection.execute("CREATE TABLE scheduler_metadata(singleton INTEGER,root_id TEXT)")
                connection.execute("INSERT INTO scheduler_metadata VALUES(1,?)", ("b" * 32,))
            content = database.read_bytes()
            with self.assertRaisesRegex(RuntimeError, "root"):
                upgrade_snapshot.snapshot(state, "a" * 32)
            self.assertEqual(database.read_bytes(), content)
            linked_state = state / "linked-state"
            linked_state.symlink_to(state, target_is_directory=True)
            with self.assertRaisesRegex(RuntimeError, "database is unsafe"):
                upgrade_snapshot.snapshot(linked_state, "b" * 32)
            self.assertEqual(database.read_bytes(), content)
