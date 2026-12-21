"""Resolve the real candidate and prepare an invocation-local shim and environment."""

import sys
from pathlib import Path
import os
import shutil
import shlex
from scripts.acceptance.skill_routing.records import digest
from scripts.acceptance.skill_routing.records import write_json
from scripts.acceptance.skill_routing.source import REPO


def _candidate_environment(run, ownership, env, delegate_bin, *, state_root, explicit_root) -> Path:
    # Resolve once, BEFORE PATH contains our shim. Programmatic callers must
    # meet the same isolation boundary as callers supplying --delegate-bin.
    selected = delegate_bin if delegate_bin is not None else shutil.which(
        "delegate", path=env.get("PATH", os.defpath))
    if selected is None:
        raise FileNotFoundError("candidate Delegate binary unavailable")
    delegate_bin = Path(selected).resolve()
    if not delegate_bin.is_file() or not os.access(delegate_bin, os.X_OK):
        raise FileNotFoundError("candidate Delegate binary missing; build before acceptance")
    candidate_path = ownership.create(
        "candidate Delegate path", run / "candidate-bin", run).directory
    executable = candidate_path / "delegate"
    source = (REPO / "scripts/acceptance/skill_routing/root_shim.py").read_text(encoding="utf-8")
    executable.write_text("#!" + sys.executable + "\n" + source.split("\n", 1)[1], encoding="utf-8")
    executable.chmod(0o700)
    fixture = run / "fixture"
    fixture.mkdir()
    calls = fixture / "agent-calls.jsonl"
    calls.touch(exist_ok=False)
    write_json(candidate_path / "runtime.json", {
        "delegate": str(delegate_bin), "backend": str(delegate_bin),
        "state_root": str(state_root), "explicit_root": explicit_root, "calls": str(calls),
    })
    env["PATH"] = str(candidate_path) + os.pathsep + env.get("PATH", "")
    candidate_env = run / "candidate-env.sh"
    previous = env.get("BASH_ENV")
    setup = (". " + shlex.quote(previous) + "\n") if previous else ""
    setup += "export PATH=" + shlex.quote(str(candidate_path)) + ':"$PATH"\n'
    candidate_env.write_text(setup, encoding="utf-8")
    env["BASH_ENV"] = str(candidate_env)
    return delegate_bin


def capture_candidate_metadata(owner, delegate_bin):
    """Observe Delegate's own identity/catalog; provider releases are not queried."""
    version = owner.capture("delegate-version", [str(delegate_bin), "--version"])
    catalog = owner.capture("delegate-catalog", [str(delegate_bin), "providers", "--json"])
    return {"delegate_version": version.read_text().strip(), "delegate_catalog_sha256": digest(catalog)}
