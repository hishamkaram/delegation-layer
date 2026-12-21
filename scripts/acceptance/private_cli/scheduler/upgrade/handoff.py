"""Change the selected generation only after the original host has joined."""

from scripts.acceptance.evidence.validation import require
from scripts.acceptance.private_cli.scheduler.cases import SchedulerCase
from scripts.acceptance.private_cli.scheduler.host import SchedulerHost
from scripts.acceptance.private_cli.scheduler.occurrences import json_object
from scripts.acceptance.private_cli.scheduler.releases import Release
from scripts.acceptance.private_cli.scheduler.upgrade.snapshot import snapshot, require_preserved
from scripts.acceptance.private_cli.scheduler.upgrade.doctor import observe_doctor


def transition(case: SchedulerCase, before, release: Release, *, candidate_version: str) -> None:
    """The one generation authority changes only after old hosting and tasks join."""
    require(case.service.stopped, "upgrade cannot change generation before old host Wait")
    case.previous_services.append(case.service)
    case.upgraded = True
    case.lifetime.delegate = case.delegate
    # Installed selection is explicit for command, host, restart and finalizer.
    case.service = SchedulerHost(case.lifetime, case.fixture.state, case.delegate, case.deadline,
                                 generation=len(case.previous_services))
    doctor_before = "migration_required" if release.schema == 1 else "compatible"
    observe_doctor(case, "before-migration", doctor_before)
    case.receipt.phase("candidate_explicit_scheduler_migrate")
    migrated = case.command("scheduler-migrate", ["scheduler", "migrate"])
    require(not migrated.get("error") and not migrated.get("failure"), "candidate scheduler migration failed")
    require(json_object(migrated.get("scheduler")).get("state") == "migrated"
            and migrated.get("root_id") == case.root_id, "candidate did not acknowledge exact scheduler migration")
    observe_doctor(case, "after-migration", "compatible")
    after = snapshot(case.fixture.state, case.root_id)
    require(before.version == release.schema, "old release wrote an unexpected scheduler schema")
    require_preserved(before, after)
    case.receipt.add_details(scheduler_upgrade={"baseline": release.version, "candidate": candidate_version,
                            "from_schema": before.version, "to_schema": after.version,
                            "explicit_migration": True, "preservation_before_new_runtime": True,
                            "old_host_joined": True, "old_tasks_closed": True,
                            "doctor_before": doctor_before, "doctor_after": "compatible", "doctor_read_only": True,
                            "reliability_state_preserved": True})
    # Existing runtime binding migration owns the bundled supervisor retarget.
    migrated_supervisor = case.command("supervisor-migrate", ["supervisor", "migrate"])
    require(not migrated_supervisor.get("error") and not migrated_supervisor.get("failure"),
            "candidate supervisor migration failed")
    observe_doctor(case, "after-supervisor-migration", "compatible", supervisor_current=True)
