"""Establish origin trust and prove readiness before admission."""

from __future__ import annotations
from pathlib import Path
import base64
import hashlib
import json
import secrets
import socket
import time
from scripts.acceptance.remote.errors import AcceptanceError
from scripts.acceptance.remote.provider import PROVIDER
from scripts.acceptance.remote.session import Exercise
from scripts.acceptance.remote.session import REMOTE_ROOT
from scripts.acceptance.remote.wire import object_value
from scripts.acceptance.remote.wire import write_json


def host_fingerprint(public: Path) -> str:
    fields = public.read_text().split()
    if len(fields) < 2:
        raise AcceptanceError("invalid generated SSH public key")
    digest = hashlib.sha256(base64.b64decode(fields[1], validate=True)).digest()
    return "SHA256:" + base64.b64encode(digest).decode().rstrip("=")


def wait_for_ssh(port: int) -> None:
    deadline = time.monotonic() + 20
    while time.monotonic() < deadline:
        try:
            with socket.create_connection(("127.0.0.1", port), timeout=1):
                return
        except OSError:
            time.sleep(0.1)
    raise AcceptanceError("owned SSH daemon did not listen")


def configure_origin(run: Exercise) -> None:
    ports = json.loads(
        run.docker(
            "inspect", "--format", "{{json .NetworkSettings.Ports}}", run.container
        )
    )
    mappings = object_value(ports, "Docker port map").get("2222/tcp")
    if not isinstance(mappings, list) or not mappings:
        raise AcceptanceError("SSH port is not published")
    mapping = object_value(mappings[0], "Docker port binding")
    port = mapping.get("HostPort")
    if not isinstance(port, str) or not port.isdigit():
        raise AcceptanceError("SSH port is not numeric")
    home = run.directory / "origin-home"
    (home / ".ssh").mkdir(parents=True, mode=0o700)
    config = (
        "Host remote-fixture remote-apple-crypto-fixture\n HostName 127.0.0.1\n User root\n"
        f" Port {port}\n IdentityFile {run.directory / 'client'}\n IdentitiesOnly yes\n"
        " IdentityAgent none\n UserKnownHostsFile none\n GlobalKnownHostsFile none\n"
        "Host remote-apple-crypto-fixture\n Include apple-crypto.conf\n"
    )
    (home / ".ssh" / "config").write_text(config)
    (home / ".ssh" / "apple-crypto.conf").write_text(
        "Ciphers ^aes128-gcm@openssh.com,aes256-gcm@openssh.com\n"
        "KexAlgorithms ^ecdh-sha2-nistp256\n"
        "MACs ^hmac-sha2-256-etm@openssh.com,hmac-sha2-256\n"
    )
    wait_for_ssh(int(port))
    run.delegate(
        "devices",
        "trust",
        "--device",
        "remote-fixture",
        "--fingerprint",
        host_fingerprint(run.directory / "server.pub"),
    )
    probe = run.delegate(
        "devices",
        "probe",
        "--device",
        "remote-fixture",
        "--remote-root",
        REMOTE_ROOT,
        "--remote-executable",
        str(run.candidate / "delegate"),
        allow=(1,),
    )
    if object_value(probe.get("remote"), "probe response").get("failure") is None:
        raise AcceptanceError("unprepared destination probe incorrectly succeeded")
    absent = run.inside(
        "python3",
        "-c",
        "from pathlib import Path;print(int(not Path('/state').exists()))",
    )
    if absent.strip() != b"1":
        raise AcceptanceError("passive probe initialized remote state")
    run.record_scenario("passive-probe", state_initialized=False)
    run.inside("mkdir", "-p", "/work")
    run.inside("chmod", "700", "/work")
    initial_brief = run.directory / "initial-brief.json"
    write_json(
        initial_brief, {"answer": "must not launch before resident preparation"}
    )
    initial_id = secrets.token_hex(16)
    refused = run.delegate(
        "dispatch",
        "--device",
        "remote-fixture",
        "--provider",
        PROVIDER,
        "--remote-root",
        REMOTE_ROOT,
        "--remote-executable",
        str(run.candidate / "delegate"),
        "--remote-cwd",
        "/work",
        "--id",
        initial_id,
        "--brief",
        str(initial_brief),
        "--budget",
        "30s",
        allow=(1,),
    )
    if not refused.get("error"):
        raise AcceptanceError("unprepared destination admitted a provider")
    created = run.inside(
        "python3",
        "-c",
        "from pathlib import Path;import sys;print(int((Path('/state/tasks')/sys.argv[1]).exists()))",
        initial_id,
    )
    if created.strip() != b"0":
        raise AcceptanceError("readiness refusal created an executable task")
    run.record_scenario("first-start-readiness", provider_admitted=False)
    run.inside(
        str(run.candidate / "delegate"),
        "--root",
        REMOTE_ROOT,
        "supervisor",
        "ensure-owner",
        "--json",
        timeout=90,
    )
    apple_probe = run.delegate(
        "devices",
        "probe",
        "--device",
        "remote-apple-crypto-fixture",
        "--remote-root",
        REMOTE_ROOT,
        "--remote-executable",
        str(run.candidate / "delegate"),
    )
    if apple_probe.get("connectivity") != "connected":
        raise AcceptanceError("Apple crypto Include did not reach the ready endpoint")
    run.record_scenario("apple-crypto-include", connectivity="connected")
