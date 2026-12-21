"""Wait for the exact expected occurrence inventory and collect through the owner."""

import sqlite3

from scripts.acceptance.evidence.validation import require
from scripts.acceptance.private_cli.scheduler.cases import SchedulerCase
from scripts.acceptance.private_cli.scheduler.occurrences import occurrence_read_busy
from scripts.acceptance.private_cli.scheduler.sequence import await_release
from scripts.acceptance.processes.observation import wait_until


def rows_for(case: SchedulerCase, schedule: str, count: int):
    def ready():
        try:
            rows = tuple(row for row in case.discover() if row.schedule_id == schedule)
        except sqlite3.OperationalError as error:
            if occurrence_read_busy(error):
                return None
            raise
        require(len(rows) <= count, "upgrade produced an extra occurrence or replay")
        return rows if len(rows) == count else None
    return wait_until(ready, timeout=case.remaining(), description="upgrade real-minute occurrence inventory")


def collect_schedule(case: SchedulerCase, schedule: str, count: int):
    case.schedule_id = schedule
    rows = rows_for(case, schedule, count)
    case.collect(rows[-1])
    await_release(case, rows[-1])
    return rows
