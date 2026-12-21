"""Exercise real historical ticks, migration, continued runtime and restart."""

import json
from pathlib import Path
import time

from scripts.acceptance.evidence.validation import require
from scripts.acceptance.private_cli.scheduler.cases import SchedulerCase
from scripts.acceptance.private_cli.scheduler.occurrences import MINUTE_NS
from scripts.acceptance.private_cli.scheduler.releases import Release
from scripts.acceptance.private_cli.scheduler.sequence import await_release, prepare_failure_hook
from scripts.acceptance.private_cli.scheduler.upgrade.snapshot import snapshot, require_runtime_preserved
from scripts.acceptance.processes.observation import wait_until
from scripts.acceptance.private_cli.scheduler.upgrade.counter import entry_count, install_entry_counter
from scripts.acceptance.private_cli.scheduler.upgrade.definitions import create_definition, delete_definitions
from scripts.acceptance.private_cli.scheduler.upgrade.handoff import transition
from scripts.acceptance.private_cli.scheduler.upgrade.history import require_history_coverage
from scripts.acceptance.private_cli.scheduler.upgrade.observations import collect_schedule, rows_for


def exercise_upgrade(case: SchedulerCase, release: Release, output: Path, *, candidate_version: str) -> None:
    entries = install_entry_counter(case)
    case.receipt.phase("released_baseline_definitions")
    wait_until(lambda: time.time_ns() % MINUTE_NS < 15_000_000_000,
               timeout=case.remaining(), description="old release creation before real UTC tick")
    completed = create_definition(case, "completed")
    hook = prepare_failure_hook(case) if release.schema == 2 else None
    paused = create_definition(case, "paused", paused=True, failure_hook=hook)
    if release.schema == 2:
        case.command("baseline-enabled-quota-policy", ["schedule", "policy", "set", paused,
                     "--quota-hold", "on", "--quota-max-hold", "2m"])
    uncertain = create_definition(case, "held-unobserved", held=True, paused=True)
    case.schedule_id = completed
    case.receipt.phase("released_baseline_completed_tick")
    case.service.start()
    completed_row, = collect_schedule(case, completed, 1)
    case.command("pause-completed-before-held", ["schedule", "pause", completed])
    case.command("resume-held-next-tick", ["schedule", "resume", uncertain])
    case.receipt.phase("released_baseline_held_tick")
    case.schedule_id = uncertain
    held_row, = rows_for(case, uncertain, 1)
    held_response = case.await_admitted(held_row)
    with case.held_lease(held_response) as lease:
        case.held(held_row, lease)
        # A second tick supplies historical paused/overlap skip spans, without
        # replacing real time, mutating a cursor, or fabricating a reservation.
        second_tick = held_row.due_ns + MINUTE_NS
        wait_until(lambda: time.time_ns() >= second_tick + 1_000_000_000,
                   timeout=case.remaining(), description="released baseline overlap/paused real tick")
        case.receipt.phase("released_baseline_stop_and_task_closure")
        case.service.stop()
        require(entry_count(entries) >= 2, "old release did not enter both finite providers")
        gate = case.lifetime.release_gate
        if gate is None:
            raise RuntimeError("held provider gate disappeared")
        gate.release()
        # Collect proves canonical outcome and closure, but the stopped old host
        # cannot observe/release its scheduler reservation.
        case.collect(held_row)
    old_rows = case.discover()
    require(all(row.schedule_id != paused for row in old_rows), "paused baseline definition launched")
    require({row.task_id for row in old_rows} == {held_row.task_id, completed_row.task_id},
            "baseline inventory differs from its two collected and canonically closed tasks")
    before = snapshot(case.fixture.state, case.root_id)
    if release.schema == 2:
        require(before.rows("schedule_hooks") and before.rows("schedule_policy") and before.rows("occurrence_results"),
                "released schema2 did not persist representative reliability state")
        require(all(not before.rows(name) for name in ("occurrence_attempts", "schedule_holds", "notification_attempts")),
                "successful released baseline unexpectedly persisted failure attempts, holds or notifications")
        columns, policies = next((columns, rows) for name, columns, rows in before.tables if name == "schedule_policy")
        require(any(row[columns.index("schedule_id")] == paused and row[columns.index("enabled")] == 1
                    and row[columns.index("max_hold")] == 120_000_000_000 for row in policies),
                "released schema2 did not retain the enabled nondefault quota policy")
    occurrence_table = next((columns, rows) for name, columns, rows in before.tables if name == "occurrences")
    columns, rows = occurrence_table
    held = next(row for row in rows if row[columns.index("task_id")] == held_row.task_id)
    require(held[columns.index("released_at_unix_nanos")] is None,
            "stopped baseline unexpectedly released the held/unobserved reservation")
    require(before.rows("skip_spans"), "baseline produced no historical skip spans")
    baseline_entries = entry_count(entries)
    require(baseline_entries == len(old_rows), "provider entries and independent old task IDs disagree")
    # The receipt stores counts/IDs; the private snapshot retains exact data.
    (output / "preservation-before.json").write_text(json.dumps({
        "schema": before.version, "root_id": before.root_id,
        "definitions": list(case.upgrade_definitions), "tasks": [row.task_id for row in old_rows],
        "skip_spans": len(before.rows("skip_spans")), "provider_entries": baseline_entries,
    }, indent=2) + "\n")
    completed_count = sum(row.schedule_id == completed for row in old_rows)
    transition(case, before, release, candidate_version=candidate_version)
    case.command("pause-unobserved-before-host", ["schedule", "pause", uncertain])
    case.receipt.phase("candidate_real_future_tick")
    wait_until(lambda: time.time_ns() % MINUTE_NS < 15_000_000_000,
               timeout=case.remaining(), description="candidate startup before future UTC tick")
    case.service.start()
    case.schedule_id = uncertain
    await_release(case, held_row)
    require(entry_count(entries) == baseline_entries, "candidate replayed a closed unobserved occurrence")
    # Pause the reconciled held schedule before enabling the completed stream.
    resume_bounds = [time.time_ns()]
    resumed = case.command("resume-candidate", ["schedule", "resume", completed])
    require(not resumed.get("failure"), "candidate could not resume preserved definition")
    future_rows = collect_schedule(case, completed, completed_count + 1)
    require(future_rows[-1].due_ns > resume_bounds[0], "candidate backfilled a tick at/before resume")
    case.command("pause-before-restart", ["schedule", "pause", completed])
    wait_until(lambda: time.time_ns() % MINUTE_NS < 15_000_000_000,
               timeout=case.remaining(), description="candidate restart before future UTC tick")
    case.restart()
    resume_bounds.append(time.time_ns())
    case.command("resume-after-restart", ["schedule", "resume", completed])
    final_rows = collect_schedule(case, completed, len(future_rows) + 1)
    require(final_rows[-1].due_ns > resume_bounds[1], "candidate restart backfilled a tick at/before resume")
    require_history_coverage(case.command("candidate-history-final", ["schedule", "history", completed]), final_rows)
    case.service.stop()
    require_runtime_preserved(before, snapshot(case.fixture.state, case.root_id), paused)
    delete_definitions(case)
    all_rows = case.discover()
    require(len({row.task_id for row in all_rows}) == len(all_rows), "upgrade/restart duplicated an occurrence identity")
    require(entry_count(entries) == len(all_rows), "provider entry count proves duplicate/missing execution")
    require(not any(row.schedule_id == paused for row in all_rows), "upgrade resumed a paused definition")
    require([row.task_id for row in all_rows if row.task_id == held_row.task_id] == [held_row.task_id],
            "upgrade replayed held occurrence")
    case.receipt.add_details(upgrade_acceptance={"preserved_definitions": len(case.upgrade_definitions),
                            "schema_verified": 2, "future_ticks": 2, "pause_resume": True,
                            "candidate_restart": True, "unobserved_closed_reservation_reconciled": True,
                            "no_replay_or_backfill": True, "provider_entries": entry_count(entries),
                            "immutable_evidence_after_runtime": True, "history_skip_coverage": True,
                            "candidate_resume_bounds": resume_bounds,
                            "future_due_times": [future_rows[-1].due_ns, final_rows[-1].due_ns],
                            "independent_task_ids": [row.task_id for row in all_rows]})
    require(final_rows[-1].task_id != future_rows[-1].task_id, "restart reused a task identity")
