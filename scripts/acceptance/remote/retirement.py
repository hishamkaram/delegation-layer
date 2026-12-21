"""Check two-sided retirement without losing retained task history."""

from __future__ import annotations
from pathlib import Path
import time
from scripts.acceptance.remote.errors import AcceptanceError
from scripts.acceptance.remote.logs import verify_logs
from scripts.acceptance.remote.session import Exercise
from scripts.acceptance.remote.wire import object_value
from scripts.acceptance.remote.wire import remote_envelope


def verify_retirement(run: Exercise, task: str, sealed_log_identity: tuple[int, str]) -> None:
    handle = "remote:" + task
    before = object_value(run.delegate("remote", "usage", handle).get("usage"), "usage report")
    paths: dict[str, list[str]] = {}
    for role, expected_families in (("origin", {"snapshot"}),
                                    ("destination", {"inputs", "outputs"})):
        report = object_value(before.get(role), "usage side")
        if report.get("role") != role or report.get("layout_version") != 2 or report.get("retired") is not False:
            raise AcceptanceError("new task usage did not select the organized byte layout")
        families = report.get("families")
        if not isinstance(families, list):
            raise AcceptanceError("usage report has no families")
        seen: set[str] = set()
        paths[role] = []
        for item in families:
            family = object_value(item, "usage family")
            name, path = family.get("family"), family.get("path")
            size, entries = family.get("bytes"), family.get("entries")
            if not isinstance(name, str) or not isinstance(path, str):
                raise AcceptanceError("usage family has no name or path")
            if name not in expected_families or name in seen:
                raise AcceptanceError("usage returned unexpected or duplicate byte families")
            seen.add(name)
            selected = Path(path)
            if (not selected.is_absolute() or len(selected.parts) < 5
                    or selected.name != name or selected.parent.name != task
                    or not selected.parents[2].name.endswith(".remote-data")):
                raise AcceptanceError("usage path is outside the task-organized data tree")
            minimum = len(b"declared SSH input\n")
            if name == "inputs":
                minimum += len(b"created by finite provider\n")
                run.inside("test", "-f", str(selected / "workspace" / "provider-created.txt"))
            if (not isinstance(size, int) or isinstance(size, bool) or size < minimum
                    or not isinstance(entries, int) or isinstance(entries, bool) or entries < 1
                    or family.get("truncated") is True or family.get("availability") != "available"):
                raise AcceptanceError("usage omitted known fixture bytes or returned an incomplete measurement")
            paths[role].append(path)
        if seen != expected_families:
            raise AcceptanceError("usage omitted an owned byte family")

    deadline = time.monotonic() + 20
    while True:
        preview = object_value(run.delegate("remote", "retire", handle, "--scope", "both", "--dry-run").get("retirement"), "retirement preview")
        pending = False
        for role in ("origin", "destination"):
            side = object_value(preview.get(role), "retirement side")
            if (side.get("role") != role or side.get("layout_version") != 2
                    or side.get("applied") is not False):
                raise AcceptanceError("retirement preview deleted bytes")
            if side.get("retirable") is not True:
                blockers = side.get("blockers")
                if (not isinstance(blockers, list) or not blockers
                        or any(blocker not in {"task_not_closed", "execution_owned", "capture_pending"}
                               for blocker in blockers)):
                    raise AcceptanceError("fixture retirement has an unexpected blocker")
                pending = True
            elif side.get("blockers") != []:
                raise AcceptanceError("retirable fixture retained contradictory blockers")
        if not pending:
            break
        if time.monotonic() >= deadline:
            raise AcceptanceError("completed fixture did not become eligible for retirement")
        time.sleep(0.1)

    for path in paths["origin"]:
        if not Path(path).is_relative_to(run.directory) or not Path(path).is_dir():
            raise AcceptanceError("preview changed the owned origin snapshot")
    for path in paths["destination"]:
        run.inside("test", "-d", path)
    applied = object_value(run.delegate("remote", "retire", handle, "--scope", "both", "--apply").get("retirement"), "retirement result")
    repeated = object_value(run.delegate("remote", "retire", handle, "--scope", "both", "--apply").get("retirement"), "repeated retirement")
    after = object_value(run.delegate("remote", "usage", handle).get("usage"), "retired usage")
    for role in ("origin", "destination"):
        if object_value(applied.get(role), "applied retirement").get("applied") is not True:
            raise AcceptanceError("retirement did not complete a requested side")
        if object_value(repeated.get(role), "idempotent retirement").get("already_done") is not True:
            raise AcceptanceError("repeated retirement did not preserve idempotence")
        usage = object_value(after.get(role), "retired usage side")
        if usage.get("retired") is not True:
            raise AcceptanceError("retired bytes were reported as retained")
        families = usage.get("families")
        if not isinstance(families, list):
            raise AcceptanceError("retired usage omitted its byte families")
        retired_paths = set()
        for item in families:
            family = object_value(item, "retired family")
            path = family.get("path")
            if not isinstance(path, str) or path in retired_paths:
                raise AcceptanceError("retired usage returned missing or duplicate paths")
            retired_paths.add(path)
            if (family.get("availability") != "retired" or family.get("bytes") != 0
                    or family.get("entries") != 0 or family.get("truncated") is True):
                raise AcceptanceError("removed bytes were not distinguished as retired")
        if retired_paths != set(paths[role]):
            raise AcceptanceError("removed bytes were not distinguished as retired")
    for path in paths["origin"]:
        if Path(path).exists():
            raise AcceptanceError("origin byte family remains after completed retirement")
    for path in paths["destination"]:
        run.inside("test", "!", "-e", path)
    for command_name in ("status", "collect"):
        if remote_envelope(run.delegate(command_name, handle)).get("publication") != "committed":
            raise AcceptanceError("retirement changed authoritative task history")
    reconciled = run.delegate("remote", "reconcile", handle)
    remote = object_value(reconciled.get("remote"), "retired reconciliation")
    if remote.get("existing") is not True or remote.get("task_record") != "created":
        raise AcceptanceError("retired accepted task became uncertain on reconciliation")
    if verify_logs(run, task, sealed=True) != sealed_log_identity:
        raise AcceptanceError("retirement changed retained raw log evidence")
    output = run.directory / "retired-downloads"
    collection = run.delegate("collect", handle, "--out", str(output))
    if (output / task / "result" / "result.txt").read_text() != "remote SSH snapshot":
        raise AcceptanceError("retirement removed sealed result evidence")
    downloads = collection.get("downloads")
    if not isinstance(downloads, list) or not any(
            object_value(item, "download report").get("availability") == "retired"
            for item in downloads):
        raise AcceptanceError("retired declared output was not reported as unavailable")
    run.record_scenario(
        "organized-storage-retirement", task_id=task,
        layout_version=2, both_sides_removed=True, history_preserved=True,
    )
