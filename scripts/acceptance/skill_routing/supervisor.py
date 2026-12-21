"""Own the private supervisor, execution deadlines and shutdown of one routing attempt."""

from pathlib import Path
from collections.abc import Callable
import shutil
import shlex
import tempfile
import time
from scripts.acceptance.lifetime.closure import validate_managed_lifetime_closure
from scripts.acceptance.processes.operations import Processes
from scripts.acceptance.supervisor.config_policy import config_for
from scripts.acceptance.skill_routing.labels import validate_nested_queue_roots
from scripts.acceptance.skill_routing.records import write_json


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
