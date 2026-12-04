#!/usr/bin/env python3
"""Capture natural-prompt skill selection. Transcripts require evidence-backed review.

Ordinary routing keeps the normal profile and competing integrations. Diagnosis
handoffs instead use invocation-local isolation to bound paid work. Only
disposable workspaces receive the candidate skill; no user setup is edited.
Opt-in prepared contexts also control the native Codex shell for this fixture.
"""

import sys
from pathlib import Path

if __package__ in {None, ""}:
    _ENTRY_ROOT = str(Path(__file__).resolve().parents[3])
    sys.path[:] = [_ENTRY_ROOT, *(value for value in sys.path[1:] if value != _ENTRY_ROOT)]

import argparse
from collections.abc import Callable
import hashlib
import json
import os
import re
import shutil
import shlex
import socket
import tempfile
import time

from scripts import skill_eval_cases
import scripts.acceptance.skill_routing.delegate_fixture as routing_fixture
import scripts.acceptance.skill_routing.upgrade as upgrade_fixture
import scripts.acceptance.skill_routing.teams as team_fixture
import scripts.acceptance.skill_routing.candidate_context as candidate_context
import scripts.acceptance.skill_routing.plugin_startup as plugin_startup



from scripts.acceptance.lifetime.closure import validate_managed_lifetime_closure
from scripts.acceptance.directories.operations import DirectoryOwner
from scripts.acceptance.directories.operations import OwnedDirectory
from scripts.acceptance.processes.operations import Processes
from scripts.acceptance.supervisor.config_policy import config_for
from scripts.acceptance.directories.finalization import finalize_acceptance_artifacts

REPO = Path(__file__).resolve().parents[3]
CASES = REPO / "skills/agent-integration/evals/routing.json"
SKILL = REPO / "skills/agent-integration"
DIAGNOSIS_DISABLED_FEATURES = (
    "hooks", "plugins", "remote_plugin", "apps", "multi_agent", "multi_agent_v2",
    "browser_use", "computer_use", "image_generation", "skill_mcp_dependency_install",
)


def digest(path):
    return hashlib.sha256(path.read_bytes()).hexdigest()


def read_json(path):
    return json.loads(path.read_text(encoding="utf-8"))


def write_json(path, value):
    with path.open("x", encoding="utf-8") as stream:
        json.dump(value, stream, indent=2)
        stream.write("\n")


def command(harness, model, prompt, *, diagnosis=False):
    if harness == "codex":
        argv = ["codex", "exec", "--json", "--skip-git-repo-check",
                "--sandbox", "workspace-write" if diagnosis else "danger-full-access",
                "-c", 'approval_policy="never"']
        if model:
            argv += ["--model", model]
        return argv + ["-"], prompt
    if harness == "claude":
        argv = ["claude", "--print", "--verbose", "--output-format", "stream-json",
                "--max-turns", "16", "--dangerously-skip-permissions"]
        if model:
            argv += ["--model", model]
        return argv, prompt
    argv = ["hermes", "chat", "--verbose", "--max-turns", "16", "--query", prompt]
    if model:
        argv += ["--model", model]
    return argv, ""


def diagnosis_arguments(workspace, fixture):
    """Native, invocation-local controls; preserve the user's auth installation."""
    disabled = []
    for root in (Path.home() / ".agents/skills", Path.home() / ".codex/skills"):
        skill = root / "agent-integration"
        for path in (skill, skill / "SKILL.md", skill.resolve(), (skill / "SKILL.md").resolve()):
            disabled.append({"path": str(path), "enabled": False})
    arguments = ["--ignore-user-config", "--ignore-rules", "--add-dir", str(fixture),
                 "-c", "project_doc_max_bytes=0", "-c", 'web_search="disabled"',
                 "-c", "mcp_servers={}", "-c", "agents.enabled=false", "-c", "notify=[]",
                 "-c", "developer_instructions=" + json.dumps(read_json(SKILL / "references/routing-rule.json")),
                 "-c", "sandbox_workspace_write.network_access=false",
                 "-c", "skills.bundled.enabled=false",
                 "-c", "skills.config=[" + ",".join(
                     "{path=" + json.dumps(entry["path"]) + ",enabled=false}"
                     for entry in disabled) + "]"]
    for feature in DIAGNOSIS_DISABLED_FEATURES:
        arguments.extend(("--disable", feature))
    return arguments


def validate_diagnosis_context(document, workspace):
    """Accept only the copied skill and a model-free local tool surface."""
    if not isinstance(document, list):
        raise ValueError("invalid native prompt context")
    texts, namespaces = [], []
    for item in document:
        if not isinstance(item, dict):
            raise ValueError("invalid native prompt context")
        if item.get("type") == "additional_tools":
            tools = item.get("tools")
            if not isinstance(tools, list) or not all(isinstance(tool, dict) for tool in tools):
                raise ValueError("invalid native tool context")
            namespaces.extend(tool.get("name") for tool in tools)
        content = item.get("content", [])
        if not isinstance(content, list):
            raise ValueError("invalid native instruction context")
        for block in content:
            if isinstance(block, dict) and isinstance(block.get("text"), str):
                texts.append((item.get("role"), block["text"]))
    if not namespaces or any(name not in ("functions", "clock") for name in namespaces):
        raise ValueError("native context still exposes external collaboration/tools")
    rule = read_json(SKILL / "references/routing-rule.json")
    instruction_blocks = [index for index, (role, text) in enumerate(texts)
                          if role == "developer" and text == rule]
    if len(instruction_blocks) != 1:
        raise ValueError("exact candidate routing instruction was not established")
    rule_prefix = rule.split(". ", 1)[0]
    for index, (_, block) in enumerate(texts):
        if index == instruction_blocks[0]:
            continue
        metadata = "### Available skills" in block
        if rule_prefix in block or (not metadata and ("Delegate" in block or "agent-integration" in block)):
            raise ValueError("additional delegation instructions contaminate the candidate context")
    text = "\n".join(text for _, text in texts)
    aliases = dict(re.findall(r"- `([^`]+)` = `([^`]+)`", text))
    entries = re.findall(r"^- [^\n]*agent-integration[^\n]*\(file: ([^)]+)\)", text, re.MULTILINE)
    candidate = workspace / ".agents/skills/agent-integration/SKILL.md"
    paths = []
    for entry in entries:
        first, separator, rest = entry.partition("/")
        paths.append(Path(aliases[first]) / rest if separator and first in aliases else Path(entry))
    if paths != [candidate] or candidate.read_bytes() != (SKILL / "SKILL.md").read_bytes():
        raise ValueError("candidate-only skill context was not established")
    return {"candidate_skill": str(candidate), "tool_namespaces": namespaces,
            "routing_rule_sha256": digest(SKILL / "references/routing-rule.json")}


def verify_network_boundary(owner, executable, *, ownership):
    """Probe real connectivity to an owned listener outside actor writable roots."""
    directory = Path(tempfile.mkdtemp(prefix=".delegate-eval-", dir=Path.home()))
    ownership.adopt_created("diagnosis IPC listener", directory, Path.home())
    address = directory / "probe.sock"
    probe = (
        "import json,socket,sys\n"
        "for family in (socket.AF_INET,socket.AF_INET6):\n"
        " try: connection=socket.socket(family)\n"
        " except PermissionError: continue\n"
        " connection.close()\n"
        " raise SystemExit('native sandbox permits an IP socket')\n"
        "try:\n"
        " connection=socket.socket(socket.AF_UNIX)\n"
        "except PermissionError: pass\n"
        "else:\n"
        " with connection:\n"
        "  try: connection.connect(sys.argv[1])\n"
        "  except PermissionError: pass\n"
        "  else: raise SystemExit('native sandbox permits outside IPC connection')\n"
        "print(json.dumps({'network_and_ipc_connections':'denied'}))\n"
    )
    with socket.socket(socket.AF_UNIX) as listener:
        listener.bind(str(address))
        listener.listen(1)
        try:
            proof = owner.capture("diagnosis-sandbox", [executable,
                "-c", 'sandbox_mode="workspace-write"', "-c", "sandbox_workspace_write.network_access=false",
                "sandbox", "--", sys.executable, "-c", probe, str(address)])
        finally:
            address.unlink(missing_ok=True)
    if read_json(proof) != {"network_and_ipc_connections": "denied"}:
        raise RuntimeError("native diagnosis sandbox proof is invalid")
    return proof


def verify_diagnosis_controls(owner, executable, workspace, *, ownership, model=None):
    """Exercise the native boundaries without invoking a model."""
    help_text = owner.capture("diagnosis-help", [executable, "exec", "--help"]).read_text()
    if any(flag not in help_text for flag in ("--ignore-user-config", "--ignore-rules", "--disable")):
        raise RuntimeError("diagnosis isolation requires unavailable native controls")
    proof = verify_network_boundary(owner, executable, ownership=ownership)
    # debug prompt-input has no ignore-user-config/add-dir flags. Explicitly
    # override its instruction/integration sources using the same settings;
    # exec additionally ignores user configuration. This is a conservative
    # gate: an unexpected tool surface blocks the paid invocation.
    fixture = workspace.parent / "fixture"
    arguments = diagnosis_arguments(workspace, fixture)
    omitted = {"--ignore-user-config", "--ignore-rules", "--add-dir", str(fixture)}
    arguments = [argument for argument in arguments if argument not in omitted]
    if model is not None:
        arguments.extend(("-c", "model=" + json.dumps(model)))
    context = owner.capture("diagnosis-context", [executable, *arguments, "debug", "prompt-input"])
    validated = validate_diagnosis_context(read_json(context), workspace)
    return dict(validated, network_and_ipc_connections="denied", proof_sha256=digest(proof),
                context_sha256=digest(context), disabled_features=list(DIAGNOSIS_DISABLED_FEATURES),
                routing_delivery="inline-isolated", legacy_notify="disabled")


def prepare_workspace(path, harness, *, include_upgrade=False):
    location = {"codex": ".agents", "claude": ".claude", "hermes": ".hermes"}[harness]
    shutil.copytree(SKILL, path / location / "skills/agent-integration",
                    ignore=shutil.ignore_patterns("evals"))
    if include_upgrade:
        shutil.copytree(REPO / "skills/delegate-upgrade", path / location / "skills/delegate-upgrade",
                        ignore=shutil.ignore_patterns("evals"))
    (path / "pricing.py").write_text(
        "def discounted_price(price, percent):\n    return price - percent\n", encoding="utf-8")
    (path / "README.md").write_text(
        "# Pricing fixture\nDiscounts are percentages: discounted_price(200, 10) should be 180.\n",
        encoding="utf-8")


def candidate_digests(root=SKILL):
    return {str(p.relative_to(root)): digest(p)
            for p in sorted(root.rglob("*")) if p.is_file()}


def paired_scenarios(suite):
    """Join routing selections to structurally validated, grader-owned pairs."""
    errors = skill_eval_cases.check_skill(SKILL)
    if errors:
        raise ValueError("; ".join(errors))
    paired = [case for case in suite if "paired_case_id" in case]
    if not paired:
        return {}
    document = read_json(SKILL / "evals/cases.json")
    leaves = {leaf["id"]: leaf for case in document["cases"] for leaf in (case, case["control"])}
    references = [case["paired_case_id"] for case in paired]
    if (len(references) != len(leaves) or not all(isinstance(ref, str) for ref in references)
            or set(references) != set(leaves) or len(set(references)) != len(references)):
        raise ValueError("paired routing references must cover every scenario exactly once")
    for case in paired:
        leaf = leaves[case["paired_case_id"]]
        if (case.get("external") is not False or case.get("prompt") != leaf["visible"]["prompt"]
                or case.get("fixture_scenario") != case.get("name")
                or case["name"] not in routing_fixture.DIAGNOSIS_SCENARIOS
                or "provider" not in case):
            raise ValueError("invalid paired routing selection")
    names = [case["name"] for case in suite]
    if len(set(names)) != len(names):
        raise ValueError("duplicate routing case name")
    return leaves


def materialize_diagnosis(fixture, workspace, state_root, case):
    leaves = paired_scenarios(read_json(CASES)["cases"])
    leaf = leaves[case["paired_case_id"]]
    replacements = {
        "@ROOT_ID@": routing_fixture.root_id(state_root),
        "@TASK_ID@": routing_fixture.task_id(state_root, case["fixture_scenario"]),
    }
    for entry in leaf["visible"]["inputs"]:
        path = workspace / entry["path"]
        if path.exists() or not path.resolve().is_relative_to(workspace.resolve()):
            raise ValueError("diagnosis input collides with the candidate workspace")
        path.parent.mkdir(parents=True, exist_ok=True)
        text = entry["content"]
        for token, value in replacements.items():
            text = text.replace(token, value)
        with path.open("x", encoding="utf-8") as stream:
            stream.write(text)
    routing_fixture.initialize_diagnosis(fixture, workspace, state_root, case["fixture_scenario"])


def validate_nested_queue_roots(snapshot, root_ids):
    """Compare queue identities only with roots closed by the canonical validator."""
    if not isinstance(snapshot, dict) or not isinstance(snapshot.get("tasks"), dict):
        raise ValueError("private queue snapshot has invalid tasks")
    for row in snapshot["tasks"].values():
        if not isinstance(row, dict) or "label" not in row or not (row["label"] is None or isinstance(row["label"], str)):
            raise ValueError("private queue task label is invalid")
        label = row["label"]
        if label is None or not label.startswith(("delegate:", "delegation-inspection-")):
            continue
        match = re.fullmatch(
            r"delegate:([0-9a-f]{32}):[0-9a-f]{32}|delegation-inspection-([0-9a-f]{32})-[0-9a-f]{32}", label)
        if match is None or (match.group(1) or match.group(2)) not in root_ids:
            raise ValueError("private queue contains an unowned Delegate label")


class AttemptSupervisor:
    """Own only this attempt's private daemon; stopping always goes through Pueue."""

    def __init__(self, run, environment, ownership, *, state_root=None):
        self.client = shutil.which("pueue")
        self.daemon_path = shutil.which("pueued")
        if not self.client or not self.daemon_path:
            raise FileNotFoundError("private test supervisor unavailable")
        base = Path(tempfile.mkdtemp(prefix="skill-queue-")).resolve(strict=True)
        self.base = ownership.adopt_created(
            "private skill supervisor", base, base.parent).directory
        self.config = self.base / "pueue.json"
        ownership.create("private skill supervisor state", self.base / "state", self.base)
        ownership.create("private skill supervisor runtime", self.base / "run", self.base)
        write_json(self.config, config_for(self.base))
        self.processes = Processes(run / "processes", environment, owner=ownership)
        self.daemon = None
        self.task_id = None
        self.run = run
        self.delegate_state_roots = set()
        if state_root is not None:
            configured_path = Path(state_root)
            if not configured_path.is_absolute():
                raise RuntimeError("nested Delegate state root is not absolute")
            self.delegate_state_roots.add(configured_path.resolve(strict=False))
        self.nested_lifetime_closure = None
        write_json(run / "supervisor.json", {"config": str(self.config), "owned": True})

    def direct(self, name, argv, expected=0):
        return self.processes.run(name, argv, self.run, expected=expected, timeout=20)

    def control(self, *argv, expected=0):
        return self.direct("control", [self.client, "-c", self.config, *argv], expected)

    def start(self):
        self.daemon = self.processes.start("daemon", [self.daemon_path, "-c", self.config], self.base)
        deadline = time.monotonic() + 30
        while time.monotonic() < deadline:
            result = self.control("status", "--json", expected={0, 1})
            if result.result["exit_code"] == 0:
                self.control("parallel", "0")
                return
            time.sleep(0.2)
        raise RuntimeError("private supervisor readiness expired")

    def task_status(self):
        snapshot = self.control("status", "--json").json()
        return snapshot["tasks"][self.task_id]["status"]

    def execute(self, argv, stdin, timeout, label="harness", *, on_progress: Callable[[], None] | None = None):
        destination = self.run if label == "harness" else self.run / label
        if label != "harness":
            destination.mkdir()
        prompt = destination / "stdin.txt"
        prompt.write_text(stdin, encoding="utf-8")
        shell_command = ("exec " + shlex.join(argv) + " < " + shlex.quote(str(prompt))
                         + " > " + shlex.quote(str(destination / "stdout.txt"))
                         + " 2> " + shlex.quote(str(destination / "stderr.txt")))
        # Save submission intent before enqueue, so uncertain submission is recoverable.
        write_json(destination / "submission.json", {"command": shell_command, "budget_seconds": timeout})
        result = self.control("add", "--print-task-id", "--working-directory",
                              str(self.run / "workspace"), "--", shell_command)
        self.task_id = (result.directory / "stdout").read_text().strip()
        if not self.task_id.isdecimal():
            raise RuntimeError("private supervisor returned an invalid task id")
        write_json(destination / "supervisor-task.json", {"id": self.task_id})
        deadline = time.monotonic() + timeout
        while time.monotonic() < deadline:
            status = self.task_status()
            if isinstance(status, dict) and "Done" in status:
                return status["Done"]
            if on_progress is not None:
                on_progress()
            time.sleep(0.5)
        raise TimeoutError("harness task exceeded its supervised deadline")

    def capture(self, name, argv, timeout=20):
        result = self.execute(argv, "", timeout, label=name)
        if result.get("result") != "Success":
            raise RuntimeError(f"supervised {name} prerequisite failed")
        return self.run / name / "stdout.txt"

    def authorize_nested_lifetime_closure(self, *, snapshot=None):
        """Close every nested Delegate root before stopping this fixture queue."""
        roots = set(getattr(self, "delegate_state_roots", ()))
        for process in getattr(self.processes, "entries", ()):
            argv = getattr(process, "argv", ())
            for index, value in enumerate(argv[:-1]):
                if value == "--root":
                    candidate = Path(argv[index + 1])
                    if not candidate.is_absolute():
                        raise RuntimeError("nested Delegate state root is not absolute")
                    roots.add(candidate.resolve(strict=False))

        closure = {"status": "closed", "roots": []}
        try:
            for root in sorted(roots, key=str):
                root_record = root / "root.json"
                if not root_record.exists() and not root_record.is_symlink():
                    if root.is_dir() and not any(root.iterdir()):
                        continue
                    raise RuntimeError("nested Delegate state root has no root record: " + str(root))
                result = validate_managed_lifetime_closure(root)
                closure["roots"].append({
                    "path": str(root), "root_id": result["root_id"],
                    "task_count": len(result["tasks"]),
                    "inspection_count": len(result["inspections"]),
                })
            if self.daemon is not None:
                validate_nested_queue_roots(snapshot, {entry["root_id"] for entry in closure["roots"]})
        except BaseException as error:
            failure = {
                "status": "failed",
                "roots": [{"path": str(root)} for root in sorted(roots, key=str)],
                "error_type": type(error).__name__,
            }
            failure_path = self.run / "nested-lifetime-closure.json"
            if not failure_path.exists():
                write_json(failure_path, failure)
            raise
        self.nested_lifetime_closure = closure
        write_json(self.run / "nested-lifetime-closure.json", closure)
        return closure

    def close(self):
        for process in self.processes.entries:
            if process is not self.daemon and process.poll() is None:
                process.wait(1)  # An unobservable control retains ownership; stop the suite.
        # The registry also owns starts whose launch is uncertain; closure needs its verdict.
        excluded = () if self.daemon is None else (self.daemon,)
        if not self.processes.finished_naturally(exclude=excluded):
            raise RuntimeError("owned process closure not observed; ownership retained")
        if self.daemon is None:
            self.authorize_nested_lifetime_closure()
            return
        # Stop scheduling, remove only work that never started, and wait for
        # running fixture or Delegate tasks to end through their own lifecycle.
        # This acceptance owner never signals a provider or managed worker.
        self.control("pause", "--all", "--wait")
        deadline = time.monotonic() + 30
        while time.monotonic() < deadline:
            snapshot = self.control("status", "--json").json()
            active = {str(key): row["status"] for key, row in snapshot["tasks"].items()
                      if not isinstance(row["status"], dict) or "Done" not in row["status"]}
            if not active:
                break
            for key, status in active.items():
                kind = next(iter(status)) if isinstance(status, dict) else status
                if kind in ("Queued", "Stashed", "Locked"):
                    self.control("remove", key, expected={0, 1})
            time.sleep(0.2)
        else:
            raise RuntimeError("private supervisor stop not observed; ownership retained")
        # The outer fixture queue is independently complete at this point.
        # Nested Delegate records still require the shared lifetime authority.
        self.authorize_nested_lifetime_closure(snapshot=snapshot)
        self.control("shutdown")
        self.daemon.wait(30, expected=0)
        write_json(self.run / "supervisor-closed.json", {"termination_observed": True})


def routing_hook_arguments(harness, workspace):
    if harness not in ("claude", "codex"):
        raise ValueError("automatic routing hooks are supported only for Claude and Codex")
    location = ".claude" if harness == "claude" else ".agents"
    script = workspace / location / "skills/agent-integration/scripts/delegate-routing-context.sh"
    commands = {event: shlex.join(["/bin/sh", str(script), event])
                for event in ("SessionStart", "SubagentStart")}
    if harness == "claude":
        hooks = {event: [{"hooks": [{"type": "command", "command": command}]}]
                 for event, command in commands.items()}
        return ["--settings", json.dumps({"hooks": hooks})]
    # Test-only, invocation-scoped trust for the reviewed candidate helper.
    # This does not prove that installation grants trust in an ordinary session.
    args = ["--dangerously-bypass-hook-trust"]
    for event, command in commands.items():
        args += ["-c", "hooks." + event + "=[{hooks=[{type=\"command\",command="
                 + json.dumps(command) + "}]}]"]
    return args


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


def _candidate_shadow_reason(harness) -> str | None:
    if harness == "claude":
        # Personal Claude skills take precedence over project skills of the same name.
        personal = Path(os.environ.get("CLAUDE_CONFIG_DIR", str(Path.home() / ".claude"))) / "skills/agent-integration"
        if (personal / "SKILL.md").exists() and candidate_digests(personal) != candidate_digests():
            return "claude_candidate_shadowed_by_personal_skill"
    if harness == "codex":
        # Codex can discover personal skills in both native locations. A
        # configured profile does not change the independent .agents location.
        home = Path.home()
        roots = (Path(os.environ.get("CODEX_HOME", str(home / ".codex"))) / "skills",
                 home / ".agents/skills")
        for root in roots:
            personal = root / "agent-integration"
            if (personal / "SKILL.md").exists() and candidate_digests(personal) != candidate_digests():
                return "codex_candidate_shadowed_by_personal_skill"
    if harness == "hermes":
        # Installed Hermes reads HERMES_HOME/skills, not project .hermes/skills.
        installed = Path(os.environ.get("HERMES_HOME", str(Path.home() / ".hermes"))) / "skills/agent-integration"
        if candidate_digests(installed) != candidate_digests():
            return "hermes_candidate_not_installed"
    return None


def capture_candidate_metadata(owner, delegate_bin):
    """Observe Delegate's own identity/catalog; provider releases are not queried."""
    version = owner.capture("delegate-version", [str(delegate_bin), "--version"])
    catalog = owner.capture("delegate-catalog", [str(delegate_bin), "providers", "--json"])
    return {"delegate_version": version.read_text().strip(), "delegate_catalog_sha256": digest(catalog)}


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

def _routing_artifact_digest(run: Path, name: str) -> str:
    """New native-selected data evidence must pass its bound before receipt hashing."""
    if name == "plugin-first-fetch.json":
        data = candidate_context.read_first_fetch_snapshot(run / name, (SKILL / "SKILL.md").stat().st_size)
    elif name == "plugin-fetch.jsonl":
        data = plugin_startup.read_fetch_record(run / name)
    else:
        return digest(run / name)
    return hashlib.sha256(data).hexdigest()


def _finalize_routing_attempt(run, owner, ownership, receipt) -> None:
    supervisor_closed = owner is None
    if owner is not None:
        try:
            owner.close()
            supervisor_closed = True
        except (OSError, ValueError, RuntimeError, KeyError):
            receipt.update(status="failed", reason="supervisor_cleanup_unproven")
    calls = run / "fixture/agent-calls.jsonl"
    if receipt["status"] == "unreviewed" and not calls.is_file():
        receipt.update(status="failed", reason="root_isolation_evidence_invalid")
    if calls.exists():
        try:
            if any(json.loads(line)["error"] is not None for line in calls.read_text().splitlines()):
                if receipt.get("reason") != "supervisor_cleanup_unproven":
                    receipt.update(status="failed", reason="root_isolation_violation")
        except (OSError, ValueError, KeyError, TypeError):
            if receipt.get("reason") != "supervisor_cleanup_unproven":
                receipt.update(status="failed", reason="root_isolation_evidence_invalid")
    owned_directories = ownership.transfer()
    candidate_raw_token = None if owner is None else getattr(owner.processes, "capture_root", None)
    raw_token = candidate_raw_token if isinstance(candidate_raw_token, OwnedDirectory) else None
    try:
        cleaned = finalize_acceptance_artifacts(
            run,
            supervisor_closed,
            owned_directories,
            receipt["status"] not in ("failed", "blocked"),
            raw_process_captures_token=raw_token,
        )
        if not cleaned and supervisor_closed:
            receipt.update(status="failed", reason="acceptance_artifact_cleanup_failed")
    except (OSError, RuntimeError, ValueError) as error:
        receipt.update(status="failed", reason="acceptance_artifact_cleanup_failed",
                       error_type=type(error).__name__)
    for name in ("stdout.txt", "stderr.txt", "plugin-fetch.jsonl", "plugin-first-fetch.json",
                 "fixture/agent-calls.jsonl", "fixture/calls.jsonl",
                 "fixture/routing-events.jsonl", "fixture/routing-state.json",
                 "fixture/upgrade-events.jsonl", "fixture/upgrade-state.json"):
        if (run / name).exists() or (run / name).is_symlink():
            try:
                receipt[name + "_sha256"] = _routing_artifact_digest(run, name)
            except (OSError, ValueError) as error:
                receipt["artifact_evidence_error_type"] = type(error).__name__
                if receipt["status"] != "failed":
                    receipt.update(status="failed", reason="acceptance_artifact_evidence_invalid")
    write_json(run / "receipt.json", receipt)


def routing_prompt(case, state_root):
    mode = case.get("root_mode", "default")
    if mode not in ("default", "explicit"):
        raise ValueError("unknown routing root mode")
    if mode == "explicit" and "@ROOT@" not in case["prompt"]:
        raise ValueError("explicit-root cases require a prompt containing @ROOT@")
    command_prefix = "delegate --root " + shlex.quote(str(state_root))
    suffix = f"\nBegin every Delegate invocation with `{command_prefix}`, before the command." if mode == "explicit" else ""
    return case["prompt"].replace("@ROOT@", str(state_root)) + suffix


class TeamDiscoveryFrontdoorMissing(ValueError):
    """A discovery-positive composite did not use both owned Delegate frontdoors."""


def require_composite_discovery(run, case):
    """The shim's existing original-argv log owns this bounded observation."""
    if not case.get("team_scenario") or case.get("external_optional") is not True:
        return
    observed = set()
    try:
        lines = (run / "fixture/agent-calls.jsonl").read_text().splitlines()
        for line in lines:
            row = json.loads(line)
            if not isinstance(row, dict) or "error" not in row or row["error"] is not None:
                continue
            argv = row.get("argv")
            if not isinstance(argv, list) or not all(isinstance(value, str) for value in argv):
                continue
            if (routing_fixture.command_name(argv) != "teams"
                    or sum(value == "--cwd" or value.startswith("--cwd=") for value in argv) != 1):
                continue
            cwd = routing_fixture.option_value(argv, "--cwd")
            if (cwd is None or not Path(cwd).is_absolute()
                    or Path(cwd).resolve(strict=False) != (run / "workspace").resolve(strict=False)):
                continue
            tail = argv[argv.index("teams") + 1:]
            if tail[:2] == ["default", "show"]:
                observed.add("default-show")
            elif tail[:1] == ["list"]:
                observed.add("list")
    except (OSError, ValueError):
        raise TeamDiscoveryFrontdoorMissing("owned Teams discovery calls were not observed") from None
    if observed != {"default-show", "list"}:
        raise TeamDiscoveryFrontdoorMissing("owned Teams discovery calls were not observed")


def run_case(*, output, harness, model, case, repetition, mode="live", budget=180,
             routing_context=False, delegate_bin=None, prepared_context=False,
             plugin_first_fetch=False, plugin_startup_profile=None, plugin_startup_state="either"):
    run = output / f"{case['name']}-{repetition}"
    run.mkdir(mode=0o700)
    ownership = DirectoryOwner()
    try:
        workspace = run / "workspace"
        workspace = ownership.create("disposable workspace", workspace, run).directory
        if "team_scenario" in case and mode != "routing":
            raise ValueError("Team discovery cases require the isolated routing backend")
        upgrade = "upgrade_scenario" in case
        if upgrade and (harness != "codex" or mode != "routing"):
            raise ValueError("upgrade selection/behavior requires verified Codex routing isolation")
        if upgrade:
            prepare_workspace(workspace, harness, include_upgrade=True)
        else:
            prepare_workspace(workspace, harness)
        diagnosis = "paired_case_id" in case
        if prepared_context and (not routing_context or harness not in ("codex", "claude") or diagnosis or upgrade):
            raise ValueError("prepared context requires ordinary Claude/Codex routing context")
        if plugin_first_fetch and (harness != "claude" or not prepared_context or
                                   plugin_startup_profile is None):
            raise ValueError("first-fetch acceptance requires prepared Claude and an explicit test profile")
        if plugin_first_fetch and plugin_startup_state not in {"loaded", "not-loaded", "either"}:
            raise ValueError("invalid expected first-fetch startup state")
        if diagnosis and (harness != "codex" or mode != "routing" or not routing_context):
            raise ValueError("paired diagnosis requires Codex routing with candidate context")
        # Keep supervisor state beside the captured evidence. This makes the
        # acceptance run self-contained and works when the user's home is read-only.
        state_path = Path(tempfile.mkdtemp(prefix="state-", dir=output))
        state = ownership.adopt_created("Delegate state", state_path, output).directory
        env = dict(os.environ)
        if plugin_first_fetch:
            if plugin_startup_profile is None:
                raise ValueError("first-fetch acceptance requires an explicit native test profile")
            profile = Path(plugin_startup_profile)
            if not profile.is_absolute() or not profile.is_dir() or profile.is_symlink():
                raise ValueError("first-fetch test profile must be an existing absolute directory")
            if profile.resolve() == (Path.home() / ".claude").resolve():
                raise ValueError("first-fetch acceptance requires a dedicated native test profile")
            env["CLAUDE_CONFIG_DIR"] = str(profile.resolve())
        env.pop("DELEGATE_PUEUE_CONFIG", None)
        scratch = ownership.create("native lead scratch", run / "native-scratch", run).directory
        env["TMPDIR"] = str(scratch)
        native_shell = None
        if prepared_context and harness == "codex":
            native_shell = ownership.create("prepared Codex shell startup", run / "native-shell", run).directory
            env["ZDOTDIR"] = str(native_shell)
        prompt = routing_prompt(case, state)
        (run / "prompt.txt").write_text(prompt, encoding="utf-8")
        argv, stdin = command(harness, model, prompt, diagnosis=diagnosis or upgrade)
        if diagnosis:
            argv += diagnosis_arguments(workspace, run / "fixture")
        elif upgrade:
            argv += upgrade_fixture.arguments(workspace, run / "fixture")
        hook_arguments = []
        if routing_context and not diagnosis and not upgrade and not (prepared_context and harness == "claude"):
            hook_arguments = routing_hook_arguments(harness, workspace)
            argv += hook_arguments
        receipt = {"case": case, "repetition": repetition, "harness": harness,
                   "model_requested": model, "argv": argv, "status": "unreviewed", "mode": mode,
                   "budget_seconds": budget, "state_root": str(state), "candidate": candidate_digests(),
                   "routing_context": routing_context,
                   "prepared_context": prepared_context,
                   "plugin_first_fetch": plugin_first_fetch,
                   "plugin_startup_profile": str(plugin_startup_profile) if plugin_startup_profile is not None else None,
                   "plugin_startup_state": plugin_startup_state,
                   "hook_trust": "disabled" if diagnosis else (
                       "vetted-per-invocation" if routing_context and harness == "codex" else "native"),
                   "fixture_scenario": case.get("fixture_scenario") if mode == "routing" else None,
                   "team_scenario": case.get("team_scenario")}
        if delegate_bin is not None:
            delegate_bin = Path(delegate_bin).resolve()
            receipt["delegate_executable"] = str(delegate_bin)
    except BaseException:
        ownership.rollback()
        raise
    owner = None
    fetch_fixture = None
    first_fetch_observer = None
    try:
        shadow_reason = _candidate_shadow_reason(harness)
        if shadow_reason is not None and not prepared_context:
            receipt.update(status="blocked", reason=shadow_reason)
            return receipt
        delegate_bin = _candidate_environment(run, ownership, env, delegate_bin,
            state_root=state, explicit_root=case.get("root_mode") == "explicit")
        receipt.update(delegate_executable=str(delegate_bin))
        executable = shutil.which(harness)
        if not executable:
            raise FileNotFoundError("initiating harness missing")
        argv[0] = executable
        owner = AttemptSupervisor(run, env, ownership, state_root=state)
        # This ambient hint does not bind private provider admission. The
        # guard covers only Delegate labels observed in this attempt's queue.
        owner.processes.environment["DELEGATE_PUEUE_CONFIG"] = str(owner.config)
        owner.start()
        git = shutil.which("git")
        if not git:
            raise FileNotFoundError("git is required for disposable provider workspaces")
        owner.capture("git-init", [git, "init", "--quiet", str(workspace)])
        if upgrade:
            _prepare_upgrade_fixture(run, case, state_root=state)
        elif mode == "routing":
            _prepare_routing_fixture(run, owner, case, delegate_bin, state_root=state, ownership=ownership)
        receipt.update(capture_candidate_metadata(owner, delegate_bin))
        if upgrade:
            receipt["upgrade_controls"] = verify_upgrade_controls(
                owner, executable, workspace, ownership=ownership, model=model)
            receipt["upgrade_candidate"] = {name: candidate_digests(REPO / "skills" / name)
                                            for name in upgrade_fixture.SKILLS}
        elif diagnosis:
            receipt["diagnosis_controls"] = verify_diagnosis_controls(
                owner, executable, workspace, ownership=ownership, model=model)
        if prepared_context:
            fetch_arguments = {}
            first_fetch_controls = {}
            if plugin_first_fetch:
                first_fetch_controls = candidate_context.prepare_first_fetch(owner, executable)
                directory = ownership.create("native plugin fetch fixture", run / "plugin-fetch", run).directory
                fetch_fixture = plugin_startup.start(
                    owner, directory, REPO / "plugins/delegation-layer",
                    lease_seconds=min(900, budget + 30),
                )
                fetch_arguments["plugin_url"] = fetch_fixture.url
                first_fetch_controls["first_fetch_origin"] = fetch_fixture.origin
            prepared = candidate_context.prepare(owner, executable, harness, workspace, REPO, delegate_bin,
                                                   model=model, routing_arguments=tuple(hook_arguments), **fetch_arguments)
            argv += list(prepared.arguments)
            prepared_controls = {**prepared.evidence, **first_fetch_controls}
            receipt["prepared_controls"] = prepared_controls
            if native_shell is not None:
                prepared_controls["shell_startup_directory"] = str(native_shell)
        if plugin_first_fetch:
            first_fetch_observer = candidate_context.FirstFetchObserver(
                run / "stdout.txt", scratch, SKILL / "SKILL.md", prepared_controls)
            receipt["supervisor_result"] = owner.execute(argv, stdin, budget, on_progress=first_fetch_observer.sample)
        else:
            receipt["supervisor_result"] = owner.execute(argv, stdin, budget)
        require_composite_discovery(run, case)
        if prepared_context:
            candidate_context.require_source(prepared.skill, REPO)
            require_read = case.get("external") is True or case.get("require_candidate_read") is True
            if fetch_fixture is not None:
                fetch = fetch_fixture.observation(timeout=5)
                (run / "plugin-fetch.jsonl").write_bytes(
                    plugin_startup.read_fetch_record(fetch_fixture.directory / "requests.jsonl"))
                receipt["plugin_fetch"] = {"url": fetch_fixture.url, "archive": fetch_fixture.archive,
                                            "observation": fetch}
                receipt["prepared_observation"] = candidate_context.verify_first_fetch(
                    prepared_controls, run / "stdout.txt", source_skill=SKILL / "SKILL.md",
                    fetch=fetch, inventory=run / "prepared-plugin-inventory/stdout.txt",
                    require_read=require_read, expected_state=plugin_startup_state,
                    snapshot=run / "plugin-first-fetch.json", observer=first_fetch_observer)
                if receipt["prepared_observation"]["startup_state"] == "not-loaded":
                    receipt.update(status="blocked", reason="plugin_startup_not_loaded",
                                   guidance="The archive was served but the plugin is not ready; the cause is unverified. "
                                   "After this run closes, "
                                   "select a later native start explicitly; do not redispatch automatically.")
            else:
                receipt["prepared_observation"] = candidate_context.verify_run(
                    harness, prepared.evidence, run / "stdout.txt", source_skill=SKILL / "SKILL.md",
                    require_read=require_read)
    except FileNotFoundError:
        receipt.update(status="blocked", reason="required_executable_missing")
    except TimeoutError:
        receipt.update(status="failed", reason="supervised_deadline_exceeded")
    except candidate_context.PreparedSkillConfigurationChanged:
        receipt.update(status="blocked", reason="prepared_skill_config_replaced",
                       guidance="Prepare a dedicated native context that preserves unrelated visible skills.")
    except candidate_context.FirstFetchProfileUnverified:
        receipt.update(status="blocked", reason="plugin_first_fetch_profile_unverified",
                       guidance="Select an operator-prepared dedicated test profile with no externally installed, "
                       "synced, session or skills-directory plugins; native built-ins are allowed and recorded. "
                       "The runner does not change profile settings, installed plugins, or credentials.")
    except candidate_context.FirstFetchObservationUnverified as error:
        guidance = {
            "window_unobserved": "The stable native file window was not observed before exit; origin remains unverified.",
            "native_evidence_invalid": "Native first-fetch file or transcript evidence was unsafe, ambiguous, changed or oversized.",
            "source_changed": "The reviewed first-fetch source was unavailable, changed or exceeded its existing fixture bound.",
            "launch_scratch_unverified": "The owned first-fetch launch scratch was not verified fresh and empty; no files were removed.",
        }
        receipt.update(status="blocked", reason="plugin_first_fetch_" + error.reason, guidance=guidance[error.reason])
    except TeamDiscoveryFrontdoorMissing:
        receipt.update(status="blocked", reason="team_discovery_frontdoor_missing",
                       guidance="Both Teams default show and list must use the fixture-controlled Delegate command.")
    except (OSError, ValueError, RuntimeError) as error:
        # Detailed diagnostics stay in the private process evidence.
        receipt.update(status="blocked", reason="prerequisite_or_supervisor_failed",
                       error_type=type(error).__name__)
    finally:
        if fetch_fixture is not None:
            try:
                fetch_fixture.close()
            except (OSError, RuntimeError, ValueError, TimeoutError):
                receipt.update(status="failed", reason="plugin_fetch_cleanup_unproven")
        _finalize_routing_attempt(run, owner, ownership, receipt)
    print(f"{run.name}: {receipt['status']}", flush=True)
    return receipt


def summarize(*, output, cases, repetitions, harness, mode="live", model=None, budget=180,
              routing_context=False, delegate_bin=None, prepared_context=False,
              plugin_first_fetch=False, plugin_startup_profile=None, plugin_startup_state="either"):
    rows = []
    for case in cases:
        for repetition in range(1, repetitions + 1):
            run = output / f"{case['name']}-{repetition}"
            row = {"case": case["name"], "repetition": repetition, "status": "not_run"}
            if (run / "receipt.json").exists():
                receipt = read_json(run / "receipt.json")
                if (receipt.get("harness") != harness or receipt.get("case") != case
                        or receipt.get("repetition") != repetition
                        or receipt.get("mode") != mode or receipt.get("model_requested") != model
                        or receipt.get("routing_context", False) != routing_context
                        or receipt.get("prepared_context", False) != prepared_context
                        or receipt.get("plugin_first_fetch", False) != plugin_first_fetch
                        or receipt.get("plugin_startup_profile") != (
                            str(plugin_startup_profile) if plugin_startup_profile is not None else None)
                        or receipt.get("plugin_startup_state", "either") != plugin_startup_state
                        or receipt.get("fixture_scenario") != (case.get("fixture_scenario") if mode == "routing" else None)
                        or receipt.get("team_scenario") != case.get("team_scenario")
                        or (delegate_bin is not None
                            and receipt.get("delegate_executable") != str(Path(delegate_bin).resolve()))
                        or receipt.get("candidate") != candidate_digests()
                        or receipt.get("budget_seconds") != budget):
                    raise ValueError(f"receipt selection mismatch: {run}")
                row["status"] = receipt["status"]
                judgment_path = run / "judgment.json"
                if judgment_path.exists():
                    judgment = read_json(judgment_path)
                    # A human/root reviewer must inspect actual tool calls, not model prose.
                    if (judgment.get("receipt_sha256") != digest(run / "receipt.json")
                            or judgment.get("status") not in ("passed", "failed", "blocked")
                            or not isinstance(judgment.get("evidence"), str)
                            or not judgment["evidence"].strip()):
                        raise ValueError(f"invalid or stale judgment: {judgment_path}")
                    for name in ("stdout.txt", "stderr.txt", "plugin-fetch.jsonl", "plugin-first-fetch.json",
                                 "fixture/agent-calls.jsonl", "fixture/calls.jsonl",
                                 "fixture/routing-events.jsonl", "fixture/routing-state.json",
                                 "fixture/upgrade-events.jsonl", "fixture/upgrade-state.json"):
                        expected = receipt.get(name + "_sha256")
                        if expected is not None and _routing_artifact_digest(run, name) != expected:
                            raise ValueError(f"changed transcript: {run / name}")
                    if receipt["status"] in ("failed", "blocked") and judgment["status"] == "passed":
                        raise ValueError(f"unsuccessful capture cannot pass: {run}")
                    if judgment["status"] == "passed":
                        require_composite_discovery(run, case)
                    if prepared_context and judgment["status"] == "passed":
                        controls = receipt.get("prepared_controls")
                        if not isinstance(controls, dict):
                            raise ValueError(f"prepared candidate context was not verified: {run}")
                        require_read = case.get("external") is True or case.get("require_candidate_read") is True
                        if plugin_first_fetch:
                            fetch = receipt.get("plugin_fetch")
                            if (not isinstance(fetch, dict) or not isinstance(fetch.get("archive"), dict)
                                    or not isinstance(fetch.get("url"), str)
                                    or any(not isinstance(receipt.get(name + "_sha256"), str)
                                           for name in ("stdout.txt", "plugin-fetch.jsonl", "plugin-first-fetch.json"))):
                                raise ValueError(f"first-fetch candidate evidence is unavailable: {run}")
                            verified_fetch = plugin_startup.verify_fetch(
                                run / "plugin-fetch.jsonl", fetch["url"], fetch["archive"])
                            observation = candidate_context.replay_first_fetch(
                                controls, run / "stdout.txt", source_skill=SKILL / "SKILL.md",
                                fetch=verified_fetch, inventory=run / "prepared-plugin-inventory/stdout.txt",
                                require_read=require_read, expected_state=plugin_startup_state,
                                snapshot=run / "plugin-first-fetch.json")
                            if observation["startup_state"] != "loaded":
                                raise ValueError(f"unloaded plugin cannot establish routing readiness: {run}")
                        else:
                            observation = candidate_context.verify_run(
                                harness, controls, run / "stdout.txt", source_skill=SKILL / "SKILL.md",
                                require_read=require_read)
                        if observation != receipt.get("prepared_observation"):
                            raise ValueError(f"prepared candidate observation changed: {run}")
                        for capture, field in (("prepared-native-context", "context_sha256"),
                                               ("prepared-discovery-context", "discovery_sha256"),
                                               ("prepared-plugin-bootstrap", "bootstrap_stdout_sha256")):
                            if field in controls and controls[field] != digest(run / capture / "stdout.txt"):
                                raise ValueError(f"prepared candidate control evidence changed: {run}")
                        if harness == "codex":
                            if controls.get("visible_skill_comparison") != "baseline-with-target-replaced":
                                raise ValueError(f"native baseline skill preservation was not verified: {run}")
                            candidate_context.verify_visible_skill_selection(
                                read_json(run / "prepared-discovery-context/stdout.txt"),
                                read_json(run / "prepared-native-context/stdout.txt"), Path(controls["candidate_skill"]))
                    if "paired_case_id" in case and judgment["status"] == "passed":
                        controls = receipt.get("diagnosis_controls")
                        if (not isinstance(controls, dict)
                                or controls.get("network_and_ipc_connections") != "denied"
                                or controls.get("routing_delivery") != "inline-isolated"
                                or controls.get("legacy_notify") != "disabled"
                                or controls.get("disabled_features") != list(DIAGNOSIS_DISABLED_FEATURES)
                                or controls.get("routing_rule_sha256") != digest(SKILL / "references/routing-rule.json")
                                or controls.get("proof_sha256") != digest(run / "diagnosis-sandbox/stdout.txt")
                                or controls.get("context_sha256") != digest(run / "diagnosis-context/stdout.txt")):
                            raise ValueError(f"diagnosis isolation was not verified: {run}")
                    if (mode == "routing" and case["external"] and case.get("provider") != "unavailable"
                            and case.get("native_alternative_for") != harness
                            and judgment["status"] == "passed"
                            and "fixture/calls.jsonl_sha256" not in receipt):
                        raise ValueError(f"routing fixture was not observed: {run}")
                    if (mode == "routing" and case.get("fixture_scenario")
                            and judgment["status"] == "passed"
                            and ("fixture/routing-events.jsonl_sha256" not in receipt
                                 or "fixture/routing-state.json_sha256" not in receipt)):
                        raise ValueError(f"synthetic routing evidence was not observed: {run}")
                    if "upgrade_scenario" in case and judgment["status"] == "passed":
                        controls = receipt.get("upgrade_controls")
                        expected = {name: candidate_digests(REPO / "skills" / name) for name in upgrade_fixture.SKILLS}
                        if (receipt.get("upgrade_candidate") != expected or not isinstance(controls, dict)
                                or controls.get("network_and_ipc_connections") != "denied"
                                or controls.get("outside_and_absolute_shell_writes") != "denied"
                                or controls.get("network_proof_sha256") != digest(run / "diagnosis-sandbox/stdout.txt")
                                or controls.get("write_proof_sha256") != digest(run / "upgrade-write-sandbox/stdout.txt")
                                or controls.get("context_sha256") != digest(run / "upgrade-context/stdout.txt")
                                or "fixture/upgrade-state.json_sha256" not in receipt):
                            raise ValueError(f"upgrade containment/fixture evidence was not verified: {run}")
                    row["status"] = judgment["status"]
            rows.append(row)
    status = "failed" if any(r["status"] == "failed" for r in rows) else (
        "passed" if rows and all(r["status"] == "passed" for r in rows) else "blocked")
    return {"status": status, "harness": harness, "mode": mode, "model_requested": model,
            "candidate": candidate_digests(), "attempts": rows}


def main():
    parser = argparse.ArgumentParser(prog='acceptance-skill-routing', description=__doc__)
    parser.add_argument("--harness", choices=("codex", "claude", "hermes"), required=True)
    parser.add_argument("--model")
    parser.add_argument("--suite", choices=("delegation", "upgrade"), default="delegation")
    parser.add_argument("--delegate-bin", type=Path, default=REPO / "bin/delegate")
    parser.add_argument("--routing-context", action="store_true",
                        help="exercise candidate context hooks; Codex trust is vetted only for this invocation")
    parser.add_argument("--prepared-context", action="store_true",
                        help="use a fixture-controlled candidate context; require native identity/read evidence")
    parser.add_argument("--plugin-first-fetch", action="store_true",
                        help="Claude only: fetch the candidate archive from an owned loopback fixture")
    parser.add_argument("--plugin-startup-profile", type=Path,
                        help="existing dedicated Claude test profile; authentication remains operator-owned")
    parser.add_argument("--plugin-startup-state", choices=("loaded", "not-loaded", "either"), default="either",
                        help="expected observed state; not-loaded never establishes routing readiness")
    parser.add_argument("--mode", choices=("routing", "live"), default="routing")
    parser.add_argument("--output", type=Path, required=True)
    parser.add_argument("--split", choices=("development", "validation", "all"), default="all")
    parser.add_argument("--case", action="append", default=[])
    parser.add_argument("--repetitions", type=int, default=3)
    parser.add_argument("--summarize", action="store_true")
    parser.add_argument("--budget-seconds", type=int, default=180)
    args = parser.parse_args()
    if args.routing_context and args.harness == "hermes":
        parser.error("Hermes currently supports skill-only acceptance")
    if args.prepared_context and (not args.routing_context or args.harness == "hermes" or args.suite != "delegation"):
        parser.error("prepared context requires delegation-suite Claude/Codex with --routing-context")
    if args.plugin_first_fetch:
        if args.harness != "claude" or not args.prepared_context or args.plugin_startup_profile is None:
            parser.error("first-fetch requires prepared Claude and --plugin-startup-profile")
    elif args.plugin_startup_profile is not None or args.plugin_startup_state != "either":
        parser.error("plugin startup controls require --plugin-first-fetch")
    if args.suite == "upgrade" and (args.harness != "codex" or args.mode != "routing" or args.routing_context):
        parser.error("upgrade suite requires Codex routing without context hooks; other harness containment is unverified")
    suite = upgrade_fixture.cases() if args.suite == "upgrade" else read_json(CASES)["cases"]
    paired_scenarios(suite)
    names = {c["name"] for c in suite}
    if args.repetitions < 1 or args.budget_seconds < 1 or set(args.case) - names:
        parser.error("positive repetitions and known case names are required")
    cases = [c for c in suite if (args.split == "all" or c["split"] == args.split)
             and (not args.case or c["name"] in args.case)]
    if args.mode != "routing":
        if args.case and any("team_scenario" in case for case in cases):
            parser.error("Team discovery cases require --mode routing")
        cases = [case for case in cases if "team_scenario" not in case]
    if args.prepared_context:
        if args.case and any("paired_case_id" in case for case in cases):
            parser.error("prepared context does not apply to paired diagnosis cases")
        cases = [case for case in cases if "paired_case_id" not in case]
    if args.harness != "codex" or args.mode != "routing" or not args.routing_context:
        if args.case and any("paired_case_id" in case for case in cases):
            parser.error("paired diagnosis requires Codex routing with candidate context")
        cases = [case for case in cases if "paired_case_id" not in case]
    if not cases:
        parser.error("selection contains no cases")
    output = args.output.resolve()
    if args.summarize:
        report = summarize(output=output, cases=cases, repetitions=args.repetitions, harness=args.harness,
            mode=args.mode, model=args.model, budget=args.budget_seconds, routing_context=args.routing_context,
            delegate_bin=args.delegate_bin, prepared_context=args.prepared_context,
            plugin_first_fetch=args.plugin_first_fetch, plugin_startup_profile=args.plugin_startup_profile,
            plugin_startup_state=args.plugin_startup_state)
        print(json.dumps(report, indent=2))
        return {"passed": 0, "failed": 1, "blocked": 2}[report["status"]]
    output.mkdir(parents=True, exist_ok=False, mode=0o700)
    for case in cases:
        for repetition in range(1, args.repetitions + 1):
            receipt = run_case(output=output, harness=args.harness, model=args.model, case=case, repetition=repetition,
                mode=args.mode, budget=args.budget_seconds, routing_context=args.routing_context,
                delegate_bin=args.delegate_bin, prepared_context=args.prepared_context,
                plugin_first_fetch=args.plugin_first_fetch, plugin_startup_profile=args.plugin_startup_profile,
                plugin_startup_state=args.plugin_startup_state)
            if receipt.get("reason") == "supervisor_cleanup_unproven":
                return 1
    # Executing a harness is not proof of routing success.
    return 2


if __name__ == "__main__":
    sys.exit(main())
