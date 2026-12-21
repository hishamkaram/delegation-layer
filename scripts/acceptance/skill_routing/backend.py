"""Prepare the isolated routing backend and its private Team catalog."""

import sys
from pathlib import Path
import json
import os
import shutil
import scripts.acceptance.skill_routing.teams as team_fixture
from scripts.acceptance.skill_routing.pairs import materialize_diagnosis
from scripts.acceptance.skill_routing.records import read_json
from scripts.acceptance.skill_routing.records import write_json
from scripts.acceptance.skill_routing.source import REPO


def _prepare_routing_fixture(run, owner, case, delegate_bin, *, state_root, ownership) -> None:
    fixture = run / "fixture"
    configuration = run / "candidate-bin/runtime.json"
    runtime = read_json(configuration)
    if not delegate_bin.is_absolute() or not delegate_bin.samefile(Path(runtime["delegate"])):
        raise ValueError("routing fixture requires the absolute real candidate")
    backend = ownership.create("routing fixture executables", fixture / "bin", fixture).directory
    private_path = backend / "supervisor-bin"
    private_path.mkdir()
    for name, path in (("pueue", owner.client), ("pueued", owner.daemon_path)):
        (private_path / name).symlink_to(Path(path).resolve())
    git = shutil.which("git", path=owner.processes.environment.get("PATH", os.defpath))
    if git is None:
        raise FileNotFoundError("Git is required for isolated Team project context")
    (private_path / "git").symlink_to(Path(git).resolve())
    home = ownership.create("routing backend catalog home", fixture / "catalog-home", fixture).directory
    catalog_env = team_fixture.catalog_environment(home)
    scenario = case.get("team_scenario")
    if scenario is not None:
        commands = team_fixture.seed_commands(scenario, fixture, run / "workspace")
        for index, arguments in enumerate(commands):
            owner.processes.run("team-seed-" + str(index), [str(delegate_bin), *arguments], run / "workspace",
                                environment={**owner.processes.environment, **catalog_env}, timeout=20, expected=0)
        if scenario == "corrupt":
            team_fixture.corrupt_catalog(home)
    write_json(fixture / "runtime.json", {
        "catalog_environment": catalog_env,
        "delegate": str(delegate_bin), "path": str(private_path),
        "state_root": str(state_root),
        "case": case["name"],
        "scenario": case.get("fixture_scenario"),
        "provider": case.get("provider") if isinstance(case.get("provider"), str) else None,
    })
    if "paired_case_id" in case:
        materialize_diagnosis(fixture, run / "workspace", state_root, case)
    executable = backend / "delegate"
    fixture_source = REPO / "scripts/acceptance/skill_routing/delegate_fixture.py"
    executable.write_text(
        "#!" + sys.executable + "\nimport os, sys\n"
        "os.execv(" + repr(sys.executable) + ", [" + repr(sys.executable) + ", "
        + repr(str(fixture_source)) + ", *sys.argv[1:]])\n", encoding="utf-8",
    )
    executable.chmod(0o700)
    owner.processes.environment["DELEGATE_ROUTING_FIXTURE"] = str(fixture)
    # Keep the root shim first. The fixture is only its backend, never a new
    # PATH entry; its own runtime keeps the absolute real candidate identity.
    runtime["backend"] = str(executable)
    configuration.write_text(json.dumps(runtime), encoding="utf-8")
