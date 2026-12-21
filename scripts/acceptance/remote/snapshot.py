"""Prove declared snapshot isolation and result collection over SSH."""

from __future__ import annotations
from scripts.acceptance.remote.errors import AcceptanceError
from scripts.acceptance.remote.logs import verify_logs
from scripts.acceptance.remote.retirement import verify_retirement
from scripts.acceptance.remote.session import Exercise


def verify_snapshot(run: Exercise) -> None:
    task = run.dispatch("snapshot", delay=0, budget="unlimited", snapshot=True, gate=True)
    budget = run.inside(
        "python3", "-c",
        "import json,sys;from pathlib import Path;"
        "r=json.loads((Path('/state/tasks')/sys.argv[1]/'task.json').read_text());"
        "print(int(r['requested_config']['budget']=='unlimited' and r['budget_nanos']==0))",
        task,
    )
    if budget.strip() != b"1":
        raise AcceptanceError("destination did not persist the explicit unlimited budget")
    (run.directory / "input-source" / "selected.txt").write_text(
        "changed after admission\n"
    )
    # The fixture keeps the provider active until live reads finish; a slow
    # caller cannot accidentally turn this into a sealed-only log check.
    try:
        run.await_fixture_invocation(task)
        verify_logs(run, task, sealed=False)
    finally:
        (run.directory / "snapshot-release").write_text("release\n")
    # The dispatch control process and SSH channel have both exited. The
    # remote provider still completes independently after the owned gate.
    envelope = run.await_terminal(task)
    if envelope.get("publication") != "committed":
        raise AcceptanceError("snapshot task did not commit")
    output = run.directory / "downloads"
    run.delegate("collect", "remote:" + task, "--out", str(output))
    selected = output / task / "files" / "selected.txt"
    if selected.read_text() != "declared SSH input\n":
        raise AcceptanceError("selected snapshot output bytes differ")
    if (
        output / task / "result" / "result.txt"
    ).read_text() != "remote SSH snapshot":
        raise AcceptanceError(
            "committed result did not fulfill the synthetic brief"
        )
    run.delegate("remote", "reconcile", "remote:" + task)
    sealed_log_identity = verify_logs(run, task, sealed=True)
    verify_retirement(run, task, sealed_log_identity)
