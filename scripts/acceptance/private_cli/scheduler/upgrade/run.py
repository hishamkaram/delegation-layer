"""Own one released installation, its observations, and cleanup."""

from dataclasses import replace
from pathlib import Path
import time
import traceback
import uuid

from scripts.acceptance.private_cli.fixture.lifetime import FixtureLifetime
from scripts.acceptance.private_cli.fixture.setup import prepare_fixture
from scripts.acceptance.private_cli.receipt import AcceptanceReceipt
from scripts.acceptance.private_cli.scheduler.acceptance import finish_case
from scripts.acceptance.private_cli.scheduler.cases import SchedulerCase
from scripts.acceptance.private_cli.scheduler.host import SchedulerHost
from scripts.acceptance.private_cli.scheduler.releases import Release, ReleaseInstaller
from scripts.acceptance.private_cli.scheduler.upgrade.arguments import UpgradeArguments
from scripts.acceptance.private_cli.scheduler.upgrade.definitions import delete_definitions
from scripts.acceptance.private_cli.scheduler.upgrade.scenario import exercise_upgrade


UPGRADE_SECONDS = 720


def run_release(args: UpgradeArguments, output: Path, release: Release) -> None:
    directory = output / release.version
    directory.mkdir(mode=0o700)
    evidence: dict[str, object] = {}
    selected = replace(args, output=directory / "receipt.json", baseline_pair_installer=ReleaseInstaller(release, evidence))
    receipt = AcceptanceReceipt(selected.output, 4, 1, {"pueue": args.pueue, "pueued": args.pueued})
    receipt.add_details(scenario="scheduler-upgrade", acceptance_scope="controlled provider fixture; no AI account")
    lifetime = FixtureLifetime()
    case = None
    failure = None
    try:
        responses = directory / "responses"
        fixture = prepare_fixture(selected, uuid.uuid4().hex, False, lifetime, responses, receipt)
        receipt.add_details(historical_distribution=evidence)
        if lifetime.old_install is None:
            raise RuntimeError("upgrade lost its released installation")
        deadline = time.monotonic() + UPGRADE_SECONDS
        host = SchedulerHost(lifetime, fixture.state, lifetime.old_install / "delegate", deadline)
        case = SchedulerCase(fixture, lifetime, responses, receipt, host, deadline)
        lifetime.delegate = case.delegate
        exercise_upgrade(case, release, directory, candidate_version=args.candidate_version)
        receipt.stage("scheduler-release-upgrade-proved")
    except BaseException as error:
        failure = error
        receipt.add_details(failure_phase=receipt.current_phase)
        (directory / "failure.txt").write_text("".join(traceback.format_exception(error)))
    finally:
        if case is not None:
            case.deadline = time.monotonic() + 45
            try:
                delete_definitions(case)
            except BaseException as error:
                failure = error if failure is None else BaseExceptionGroup("upgrade and definition cleanup failed", [failure, error])
        finish_case(args=selected, case=case, lifetime=lifetime, receipt=receipt, failure=failure)
