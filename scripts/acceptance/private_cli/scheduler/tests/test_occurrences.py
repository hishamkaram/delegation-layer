"""Require read-only occurrence discovery before cleanup."""

from contextlib import closing
from pathlib import Path
import sqlite3
import sys
import unittest
from unittest.mock import patch

repository_root = str(Path(__file__).resolve().parents[5])
if repository_root not in sys.path:
    sys.path.insert(0, repository_root)

from scripts.acceptance.private_cli.scheduler.occurrences import MINUTE_NS
from scripts.acceptance.private_cli.scheduler.occurrences import Occurrence
from scripts.acceptance.private_cli.scheduler.occurrences import read_occurrences
from scripts.acceptance.private_cli.scheduler.occurrences import require_occurrences
from scripts.acceptance.private_cli.scheduler.occurrences import timestamp_ns
from scripts.acceptance.private_cli.scheduler.tests.driver import DriverFixture
from scripts.acceptance.private_cli.scheduler.tests.driver import FIRST_ID
from scripts.acceptance.private_cli.scheduler.tests.driver import ROOT_ID
from scripts.acceptance.private_cli.scheduler.tests.driver import SCHEDULE_ID
from scripts.acceptance.private_cli.scheduler.tests.driver import SECOND_ID


class OccurrenceInventoryTests(DriverFixture):
    def database(self, rows=()):
        directory = self.state / ".scheduler"
        directory.mkdir()
        database = directory / "schedules.sqlite"
        # This is a unit-owned discovery fixture, never a production database.
        with closing(sqlite3.connect(database)) as connection, connection:
            connection.execute("CREATE TABLE scheduler_metadata(singleton INTEGER PRIMARY KEY, root_id TEXT)")
            connection.execute("INSERT INTO scheduler_metadata VALUES (1, ?)", (ROOT_ID,))
            connection.execute("CREATE TABLE occurrences(task_id TEXT, schedule_id TEXT, due_unix_nanos INTEGER)")
            connection.executemany("INSERT INTO occurrences VALUES (?, ?, ?)", rows)
        return database

    def test_occurrence_discovery_is_read_only_and_ordered(self):
        database = self.database(((SECOND_ID, SCHEDULE_ID, 2 * MINUTE_NS), (FIRST_ID, SCHEDULE_ID, MINUTE_NS)))
        before = database.read_bytes()
        observed = read_occurrences(self.state, ROOT_ID)
        self.assertEqual(observed, (Occurrence(FIRST_ID, SCHEDULE_ID, MINUTE_NS), Occurrence(SECOND_ID, SCHEDULE_ID, 2 * MINUTE_NS)))
        self.assertEqual(database.read_bytes(), before)
        self.assertFalse(database.with_name(database.name + "-journal").exists())

    def test_missing_occurrence_database_is_never_created(self):
        with self.assertRaises(FileNotFoundError):
            read_occurrences(self.state, ROOT_ID)
        self.assertFalse((self.state / ".scheduler").exists())

    def test_discovery_rejects_wrong_root_and_nonminute_due_time(self):
        self.database(((FIRST_ID, SCHEDULE_ID, MINUTE_NS + 1),))
        with self.assertRaisesRegex(RuntimeError, "different root"):
            read_occurrences(self.state, "f" * 32)
        with self.assertRaisesRegex(RuntimeError, "invalid due time"):
            read_occurrences(self.state, ROOT_ID)

    def test_symlinked_occurrence_database_is_refused(self):
        database = self.database()
        moved = database.with_name("other.sqlite")
        database.rename(moved)
        database.symlink_to(moved.name)
        with self.assertRaisesRegex(RuntimeError, "unsafe"):
            read_occurrences(self.state, ROOT_ID)

    def test_read_only_discovery_never_observes_cached_verdict_columns(self):
        database = self.database(((FIRST_ID, SCHEDULE_ID, MINUTE_NS),))
        statements = []
        connect = sqlite3.connect

        def observe(location, **options):
            self.assertTrue(location.endswith("?mode=ro"))
            self.assertIs(options["uri"], True)
            connection = connect(location, **options)
            connection.set_trace_callback(statements.append)
            return connection

        with patch("scripts.acceptance.private_cli.scheduler.occurrences.sqlite3.connect", side_effect=observe):
            self.assertEqual(read_occurrences(self.state, ROOT_ID)[0].task_id, FIRST_ID)
        self.assertTrue(database.is_file())
        self.assertEqual(len(statements), 2)
        self.assertTrue(all(statement.startswith("SELECT ") for statement in statements))
        self.assertFalse(any("publication" in statement or "release" in statement for statement in statements))

    def test_inventory_checks_reject_duplicate_ids_backlog_and_wrong_schedule(self):
        rows = (Occurrence(FIRST_ID, SCHEDULE_ID, MINUTE_NS), Occurrence(FIRST_ID, SCHEDULE_ID, 2 * MINUTE_NS))
        with self.assertRaisesRegex(RuntimeError, "reused"):
            require_occurrences(rows, SCHEDULE_ID, (MINUTE_NS, 2 * MINUTE_NS))
        with self.assertRaisesRegex(RuntimeError, "inventory"):
            require_occurrences(rows, SCHEDULE_ID, (MINUTE_NS,))
        with self.assertRaisesRegex(RuntimeError, "inventory"):
            require_occurrences(rows[:1], "e" * 32, (MINUTE_NS,))

    def test_discovery_registers_every_id_before_a_wrong_schedule_assertion(self):
        service = self.service()
        self.database(((FIRST_ID, SCHEDULE_ID, MINUTE_NS), (SECOND_ID, "e" * 32, MINUTE_NS)))
        case = self.case(service)
        with self.assertRaisesRegex(RuntimeError, "different schedule"):
            case.occurrences(2)
        self.assertEqual(set(self.lifetime.attempted_task_ids), {FIRST_ID, SECOND_ID})

    def test_public_timestamp_keeps_nanoseconds_and_utc_semantics(self):
        self.assertEqual(timestamp_ns("1970-01-01T00:01:00.000000001Z"), MINUTE_NS + 1)


if __name__ == "__main__":
    unittest.main()
