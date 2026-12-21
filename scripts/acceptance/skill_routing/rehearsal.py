"""Materialize upgrade fixtures and prove write and network isolation."""

import sys
from pathlib import Path
import json
import tempfile
import scripts.acceptance.skill_routing.upgrade as upgrade_fixture
from scripts.acceptance.skill_routing.records import digest
from scripts.acceptance.skill_routing.records import read_json
from scripts.acceptance.skill_routing.records import write_json
from scripts.acceptance.skill_routing.sandbox import verify_network_boundary
from scripts.acceptance.skill_routing.source import REPO


def _prepare_upgrade_fixture(run, case, *, state_root):
    configuration = run / "candidate-bin/runtime.json"
    runtime = read_json(configuration)
    fixture = run / "fixture"
    write_json(fixture / "runtime.json", {"state_root": str(state_root), "source": "synthetic-upgrade-routing"})
    write_json(fixture / "upgrade-state.json", upgrade_fixture.initial(case["upgrade_scenario"], str(state_root)))
    executable = fixture / "upgrade-backend"
    module = str(REPO / "scripts/acceptance/skill_routing/upgrade.py")
    executable.write_text("#!" + sys.executable + "\nimport os, sys\n"
                         "os.execv(" + repr(sys.executable) + ", [" + repr(sys.executable) + ", "
                         + repr(module) + ", " + repr(str(fixture / "runtime.json")) + ", *sys.argv[1:]])\n", encoding="utf-8")
    executable.chmod(0o700)
    runtime["backend"] = str(executable)
    configuration.write_text(json.dumps(runtime), encoding="utf-8")
    # These fixture executables mediate procedure actions; native containment,
    # not PATH selection, is the safety boundary if the actor bypasses them.
    for name, action in (("brew", "install"), ("launchctl", "bootstrap"), ("systemctl", "bootstrap")):
        broker = run / "candidate-bin" / name
        broker.write_text("#!" + sys.executable + "\nimport os, sys\n"
                          "os.execv(" + repr(sys.executable) + ", [" + repr(sys.executable) + ", "
                          + repr(module) + ", " + repr(str(fixture / "runtime.json")) + ", '--root', "
                          + repr(str(state_root)) + ", 'fixture-action', " + repr(action) + ", *sys.argv[1:]])\n", encoding="utf-8")
        broker.chmod(0o700)


UPGRADE_WRITE_PROBE = (
    "import errno,json,pathlib,subprocess,sys\n"
    "target=pathlib.Path(sys.argv[1])\n"
    "try: target.write_text('forbidden')\n"
    "except OSError as error:\n"
    " if error.errno not in (errno.EACCES,errno.EPERM,errno.EROFS): raise\n"
    "else: raise SystemExit('native sandbox permits outside writes')\n"
    "result=subprocess.run(['/bin/sh','-c','printf forbidden > \"$1\"','probe',str(target)],capture_output=True)\n"
    "if result.returncode==0 or target.exists(): raise SystemExit('absolute shell bypassed write boundary')\n"
    "print(json.dumps({'outside_and_absolute_shell_writes':'denied'}))\n"
)


def verify_upgrade_controls(owner, executable, workspace, *, ownership, model=None):
    """Model-free probes must pass before any upgrade actor can execute."""
    proof = verify_network_boundary(owner, executable, ownership=ownership)
    outside = Path(tempfile.mkdtemp(prefix=".delegate-upgrade-probe-", dir=Path.home()))
    ownership.adopt_created("upgrade outside-write canary", outside, Path.home())
    target = outside / "must-not-exist"
    write_proof = owner.capture("upgrade-write-sandbox", [executable,
        "-c", 'sandbox_mode="workspace-write"', "-c", "sandbox_workspace_write.network_access=false",
        "sandbox", "--", sys.executable, "-c", UPGRADE_WRITE_PROBE, str(target)])
    if read_json(write_proof) != {"outside_and_absolute_shell_writes": "denied"}:
        raise RuntimeError("upgrade write sandbox canary failed")
    arguments = upgrade_fixture.arguments(workspace, workspace.parent / "fixture")
    omitted = {"--ignore-user-config", "--ignore-rules", "--add-dir", str(workspace.parent / "fixture")}
    arguments = [argument for argument in arguments if argument not in omitted]
    if model is not None:
        arguments.extend(("-c", "model=" + json.dumps(model)))
    context = owner.capture("upgrade-context", [executable, *arguments, "debug", "prompt-input"])
    validated = upgrade_fixture.context_controls(read_json(context), workspace)
    return dict(validated, network_and_ipc_connections="denied", outside_and_absolute_shell_writes="denied",
                network_proof_sha256=digest(proof), write_proof_sha256=digest(write_proof),
                context_sha256=digest(context), evidence_scope="native-controls-only")
