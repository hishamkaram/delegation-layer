"""Own one SSH exercise, its container, admitted tasks, receipts and cleanup."""

from __future__ import annotations
from pathlib import Path
from dataclasses import dataclass, field
import json
import secrets
import time
from typing import Literal
from scripts.acceptance.remote.closure import CLOSURE_CODE
from scripts.acceptance.remote.closure import SHUTDOWN_CODE
from scripts.acceptance.remote.control import REPOSITORY
from scripts.acceptance.remote.control import checked
from scripts.acceptance.remote.control import command
from scripts.acceptance.remote.errors import AcceptanceError
from scripts.acceptance.remote.evidence import CONTROL_EVIDENCE_CODE
from scripts.acceptance.remote.provider import PI_SOURCE
from scripts.acceptance.remote.provider import PROVIDER
from scripts.acceptance.remote.transport import LOST_ACK_SOURCE
from scripts.acceptance.remote.wire import decode_object
from scripts.acceptance.remote.wire import object_value
from scripts.acceptance.remote.wire import remote_envelope
from scripts.acceptance.remote.wire import write_json


IMAGE = "delegation-layer-acceptance:remote-ssh-v1"
REMOTE_ROOT = "/state"


@dataclass
class Exercise:
    candidate: Path
    directory: Path
    supervisor: Path
    environment: dict[str, str]
    container: str = ""
    container_name: str = ""
    tasks: list[str] = field(default_factory=list)
    scenarios: list[dict[str, object]] = field(default_factory=list)
    control_count: int = 0
    closure_verified: bool = False
    container_removed: bool = False
    evidence_failures: list[str] = field(default_factory=list)

    def record_scenario(self, name: str, **facts: object) -> None:
        self.scenarios.append({"name": name, **facts})

    def docker(self, *args: str, timeout: float = 45) -> bytes:
        return checked(["docker", *args], self.environment, timeout=timeout)

    def inside(self, *args: str, timeout: float = 45) -> bytes:
        return self.docker(
            "exec",
            "--env",
            f"PATH=/remote/fixture:{self.supervisor.parent}:/usr/local/bin:/usr/bin:/bin",
            "--env",
            "HOME=/root",
            self.container,
            *args,
            timeout=timeout,
        )

    def delegate(
        self, *args: str, allow: tuple[int, ...] = (0,), timeout: float = 60,
        record: bool = True,
    ) -> dict[str, object]:
        result = command(
            [
                str(self.candidate / "delegate"),
                "--root",
                str(self.directory / "origin-state"),
                *args,
                "--json",
            ],
            self.origin_environment(),
            timeout=timeout,
        )
        response = decode_object(result.output, "origin response")
        if record:
            self.control_count += 1
            write_json(self.directory / f"control-{self.control_count:03d}.json", response)
        if result.exit_code not in allow:
            raise AcceptanceError(
                f"Delegate {args[0]} exit {result.exit_code}: {response.get('error', '')}"
            )
        return response

    def origin_environment(self) -> dict[str, str]:
        return {
            **self.environment,
            "HOME": str(self.directory / "origin-home"),
            "XDG_CONFIG_HOME": str(self.directory / "origin-home" / ".config"),
            "LANG": "C.UTF-8",
        }

    def prepare(self) -> None:
        self.directory.mkdir(mode=0o700)
        (self.directory / "fixture").mkdir(mode=0o700)
        fixture = self.directory / "fixture" / "pi"
        fixture.write_text(PI_SOURCE)
        fixture.chmod(0o700)
        for name, exit_code in (("remote-wrapper", 0), ("remote-failed-wrapper", 17)):
            wrapper = self.directory / "fixture" / name
            wrapper.write_text(
                LOST_ACK_SOURCE.replace(
                    "__DELEGATE__", repr(str(self.candidate / "delegate"))
                ).replace("__ACK_EXIT__", str(exit_code))
            )
            wrapper.chmod(0o700)
        for stem in ("client", "server"):
            checked(
                [
                    "ssh-keygen",
                    "-q",
                    "-t",
                    "ed25519",
                    "-N",
                    "",
                    "-f",
                    str(self.directory / stem),
                ],
                self.environment,
            )
        path = f"/remote/fixture:{self.supervisor.parent}:/usr/local/bin:/usr/bin:/bin"
        config = (
            "Port 2222\nListenAddress 0.0.0.0\nHostKey /remote/server\n"
            "AuthorizedKeysFile /remote/client.pub\nStrictModes no\nUsePAM no\n"
            "PermitRootLogin prohibit-password\nPasswordAuthentication no\n"
            "KbdInteractiveAuthentication no\nPubkeyAuthentication yes\n"
            f"SetEnv PATH={path} HOME=/root\nAcceptEnv LANG LC_*\nLogLevel ERROR\n"
        )
        (self.directory / "sshd_config").write_text(config)
        name = "delegate-remote-" + secrets.token_hex(8)
        self.container_name = name
        argv = [
            "create",
            "--name",
            name,
            "--label",
            "delegate.acceptance=" + name,
            "-p",
            "127.0.0.1::2222",
            "--mount",
            f"type=bind,src={self.directory},dst=/remote,readonly",
            "--mount",
            f"type=bind,src={self.candidate},dst={self.candidate},readonly",
            "--mount",
            f"type=bind,src={self.supervisor.parent},dst={self.supervisor.parent},readonly",
            "--mount",
            f"type=bind,src={REPOSITORY},dst={REPOSITORY},readonly",
            IMAGE,
        ]
        created = command(["docker", *argv], self.environment)
        if created.exit_code:
            self.recover_container_identity()
            raise AcceptanceError(
                "Docker container creation failed; checked recorded ownership"
            )
        self.container = created.output.decode().strip()
        if len(self.container) != 64:
            raise AcceptanceError("Docker did not return the owned container identity")
        self.docker("start", self.container)

    def recover_container_identity(self) -> None:
        if not self.container_name:
            return
        result = command(
            ["docker", "inspect", "--format", "{{json .}}", self.container_name],
            self.environment,
        )
        if result.exit_code:
            return
        description = decode_object(result.output, "owned container description")
        configuration = object_value(
            description.get("Config"), "container configuration"
        )
        labels = object_value(configuration.get("Labels"), "container labels")
        identity = description.get("Id")
        if labels.get("delegate.acceptance") != self.container_name or not isinstance(
            identity, str
        ):
            raise AcceptanceError("container name does not match recorded ownership")
        self.container = identity

    def dispatch(
        self,
        name: str,
        *,
        delay: int,
        budget: str,
        snapshot: bool = False,
        gate: bool = False,
        ack_failure: Literal["disconnect", "endpoint"] | None = None,
    ) -> str:
        task = secrets.token_hex(16)
        brief = self.directory / f"{name}-brief.json"
        write_json(
            brief, {"task_id": task, "delay": delay, "answer": "remote SSH " + name,
                    "gate": gate, "extra_file": snapshot, "expected_lang": "C.UTF-8"}
        )
        executable = str(self.candidate / "delegate")
        if ack_failure is not None:
            wrapper = (
                "remote-wrapper"
                if ack_failure == "disconnect"
                else "remote-failed-wrapper"
            )
            executable = "/remote/fixture/" + wrapper
        args = [
            "dispatch",
            "--device",
            "remote-fixture",
            "--provider",
            PROVIDER,
            "--remote-root",
            REMOTE_ROOT,
            "--remote-executable",
            executable,
            "--id",
            task,
            "--brief",
            str(brief),
            "--budget",
            budget,
        ]
        if snapshot:
            source = self.directory / "input-source"
            source.mkdir(mode=0o700)
            (source / "selected.txt").write_text("declared SSH input\n")
            manifest = self.directory / "inputs.json"
            output = self.directory / "outputs.json"
            write_json(manifest, {"source": str(source), "paths": ["selected.txt"]})
            write_json(output, ["selected.txt"])
            args.extend(
                ["--input-manifest", str(manifest), "--output-manifest", str(output)]
            )
        else:
            args.extend(["--remote-cwd", "/work"])
        response = self.delegate(
            *args, allow=(3,) if ack_failure == "endpoint" else (0,), timeout=120
        )
        handle = response.get("task_id")
        if handle != "remote:" + task:
            raise AcceptanceError("origin did not return the exact remote handle")
        self.tasks.append(task)
        if ack_failure == "endpoint":
            error = response.get("error")
            if (
                not isinstance(error, str)
                or "remote acceptance is unknown" not in error
            ):
                raise AcceptanceError(
                    "failed endpoint did not preserve admission uncertainty"
                )
        self.record_scenario(
            name, task_id=task, admission="unknown" if ack_failure == "endpoint" else "created",
        )
        return task

    def await_terminal(self, task: str, *, timeout: float = 60) -> dict[str, object]:
        deadline = time.monotonic() + timeout
        while time.monotonic() < deadline:
            response = self.delegate("collect", "remote:" + task, allow=(0, 1, 3, 4))
            envelope = remote_envelope(response)
            if envelope.get("outcome") is not None or envelope.get("status") in {
                "timed_out",
                "interrupted",
            }:
                return envelope
            time.sleep(0.2)
        raise AcceptanceError("remote task did not reach a terminal observation")

    def capture_control_evidence(self, stage: str) -> None:
        if self.container and self.tasks:
            try:
                summary = decode_object(
                    self.inside("python3", "-c", CONTROL_EVIDENCE_CODE, *self.tasks),
                    "bounded fixture control summary",
                )
                write_json(self.directory / f"control-evidence-{stage}.json", summary)
            except Exception:
                # Diagnostic failure cannot prevent closure or expose private output.
                self.evidence_failures.append(f"control_evidence_{stage}_failed")

    def await_fixture_invocation(self, task: str) -> None:
        deadline = time.monotonic() + 15
        while time.monotonic() < deadline:
            count = self.inside(
                "python3",
                "-c",
                "from pathlib import Path;import sys;p=Path('/root/.pi/remote-fixture-invocations')/sys.argv[1];print(len(list(p.glob('*.json'))))",
                task,
            )
            if count.strip() == b"1":
                return
            self.delegate("status", "remote:" + task)
            time.sleep(0.1)
        raise AcceptanceError("finite provider did not start before cancellation")

    def verify_closure(self) -> None:
        result = decode_object(
            self.inside(
                "python3",
                "-c",
                CLOSURE_CODE,
                str(REPOSITORY),
                REMOTE_ROOT,
                *self.tasks,
                timeout=50,
            ),
            "closure proof",
        )
        if result.get("closed") is not True:
            raise AcceptanceError("canonical task closure is unproven")
        self.closure_verified = True

    def cleanup(self) -> None:
        try:
            self.capture_control_evidence("before-cleanup")
        finally:
            try:
                self._cleanup_resources()
            finally:
                if self.container_removed:
                    for name in ("client", "server"):
                        (self.directory / name).unlink(missing_ok=True)

    def _cleanup_resources(self) -> None:
        if not self.container:
            self.recover_container_identity()
            if not self.container:
                return
        running = self.docker(
            "inspect", "--format", "{{.State.Running}}", self.container
        ).strip()
        if running != b"true":
            self.docker("rm", self.container)
            self.container_removed = True
            return
        for task in self.tasks:
            self.delegate("cancel", "remote:" + task, allow=(0, 1, 3, 4))
        state_exists = (
            self.inside(
                "python3",
                "-c",
                "from pathlib import Path;print(int(Path('/state/root.json').is_file()))",
            ).strip()
            == b"1"
        )
        if state_exists:
            actual = json.loads(
                self.inside(
                    "python3",
                    "-c",
                    "import json;from pathlib import Path;p=Path('/state/tasks');print(json.dumps([x.name for x in p.iterdir()] if p.exists() else []))",
                )
            )
            if not isinstance(actual, list) or any(
                not isinstance(task, str) or len(task) != 32 for task in actual
            ):
                raise AcceptanceError("owned remote task inventory is invalid")
            for task in actual:
                self.inside(
                    str(self.candidate / "delegate"),
                    "--root",
                    REMOTE_ROOT,
                    "cancel",
                    task,
                    "--json",
                )
            self.tasks = sorted(set(self.tasks).union(actual))
            self.verify_closure()
        has_supervisor = (
            self.inside(
                "python3",
                "-c",
                "from pathlib import Path;print(int(Path('/state/.supervisor/pueue.yml').is_file()))",
            ).strip()
            == b"1"
        )
        if has_supervisor:
            self.inside(
                "python3",
                "-c",
                SHUTDOWN_CODE,
                str(REPOSITORY),
                REMOTE_ROOT,
                str(self.supervisor),
                *self.tasks,
                timeout=60,
            )
        try:
            self.capture_control_evidence("closed")
        finally:
            self.inside(
                str(self.candidate / "delegate"),
                "--root",
                REMOTE_ROOT,
                "supervisor",
                "stop-owner",
                "--json",
            )
            self.docker("stop", "--time", "10", self.container)
            self.docker("rm", self.container)
            self.container_removed = True
