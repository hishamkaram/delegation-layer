"""Send one guidance message to a running task through Delegate."""

from __future__ import annotations

import secrets

from scripts.acceptance.evidence.records import parse_json_output
from scripts.acceptance.evidence.validation import require
from scripts.acceptance.paths.operations import write_bytes


def send(owner, name: str, task_id: str, text: str) -> str:
    """Return the message ID once Delegate has recorded the message."""
    message_id = secrets.token_hex(16)
    path = owner.briefs / f"{name}.txt"
    write_bytes(path, text.encode())
    argv: list[object] = [*owner.task_command_prefix(), "steer", task_id, "--brief", path, "--id", message_id, "--json"]
    response = parse_json_output(owner.direct(name, argv, expected=0, timeout=45), name)
    delivery = response.get("delivery")
    require(isinstance(delivery, dict) and delivery.get("message_id") == message_id,
            f"{name} was not durably queued")
    return message_id
