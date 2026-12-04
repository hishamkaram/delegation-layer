"""Controlled synchronous command hook; no real user input is retained."""

from __future__ import annotations

import argparse
from pathlib import Path
import sys

if __package__ in (None, ""):
    sys.path.insert(0, str(Path(__file__).resolve().parents[4]))

from scripts.acceptance.native.compatibility.fixture import FixtureError, MAX_MESSAGE_BYTES, parse_record
from scripts.acceptance.native.compatibility.journal import Journal


def run_hook(data: bytes, event: str, fail: bool, journal: Journal) -> int:
    record = parse_record(data)
    if record.get("hook_event_name") != event or not isinstance(record.get("tool_name"), str):
        raise FixtureError("controlled hook input does not match the selected event")
    phase = "pre" if event == "PreToolUse" else "post"
    journal.record("hook", phase=phase, outcome="failed" if fail else "passed")
    return 1 if fail else 0


def main(argv: list[str] | None = None) -> int:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--state", required=True, type=Path)
    parser.add_argument("--nonce", required=True)
    parser.add_argument("--event", required=True, choices=("PreToolUse", "PostToolUse"))
    parser.add_argument("--result", required=True, choices=("pass", "fail"))
    args = parser.parse_args(argv)
    try:
        with Journal(args.state, args.nonce, "hook") as journal:
            result = run_hook(sys.stdin.buffer.read(MAX_MESSAGE_BYTES + 1), args.event, args.result == "fail", journal)
        if result:
            print("Controlled synchronous hook failure.", file=sys.stderr)
        return result
    except (FixtureError, OSError, ValueError, UnicodeError):
        print("Invalid bounded controlled hook input.", file=sys.stderr)
        return 2


if __name__ == "__main__":
    raise SystemExit(main())
