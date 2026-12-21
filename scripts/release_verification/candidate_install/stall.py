"""Bounded diagnostics for a timed-out bootstrap control command."""

from __future__ import annotations

from pathlib import Path
import errno
import os
import stat
import subprocess
import sys
import time
from collections.abc import Callable

from scripts.release_verification.candidate_install.fault import _fault


# The stall snapshot's bounds keep the private receipt small.
STACK_DUMP_LIMIT = 64 * 1024


STATE_ENTRY_LIMIT = 256


PROCESS_ROW_LIMIT = 128


# The Go runtime's first line when it answers SIGQUIT with every goroutine's stack.
STACK_DUMP_MARKER = b"SIGQUIT: quit"


SUPERVISOR_COMMANDS = frozenset(("delegate", "delegate-run", "pueue", "pueued"))


def _control_timeout(primary: Exception) -> subprocess.TimeoutExpired | None:
    """The timeout behind a failure: raised directly, or the cause of a command the reap could not end."""
    if isinstance(primary, subprocess.TimeoutExpired):
        return primary
    if isinstance(primary, RuntimeError) and isinstance(primary.__cause__, subprocess.TimeoutExpired):
        return primary.__cause__
    return None


def _stall_snapshot(timeout: subprocess.TimeoutExpired, state: object) -> dict[str, object]:
    """Where a timed-out control command and its supervisor stood, before this failure's supervisor shutdown."""
    return {
        "direct_process_pid": getattr(timeout, "process_pid", None),
        "stacks": stack_dump(timeout.stderr or b""),
        "processes": _observed(lambda: supervisor_processes(_process_table())),
        "state_entries": (_observed(lambda: state_entries(Path(state))) if isinstance(state, str)
                          else {"error": {"type": "StateUnselected", "message": "no state root was selected"}}),
    }


def _observed(observe: Callable[[], dict[str, object]]) -> dict[str, object]:
    """One diagnostic observation, or the fault that prevented it; neither changes the original failure."""
    try:
        return observe()
    except Exception as error:
        return {"error": _fault(error)}


def stack_dump(stderr: bytes) -> dict[str, object]:
    """The runtime stack dump a SIGQUIT left at the end of a control command's stderr, bounded."""
    start = stderr.find(STACK_DUMP_MARKER)
    if start < 0:
        return {"present": False}
    dump = stderr[start:]
    return {"present": True, "bytes": len(dump), "truncated": len(dump) > STACK_DUMP_LIMIT,
            "text": dump[:STACK_DUMP_LIMIT].decode("utf-8", errors="replace")}


def supervisor_processes(table: str) -> dict[str, object]:
    """The Delegate and Pueue rows of ``_process_table`` output, bounded; no process arguments are kept."""
    rows: list[dict[str, object]] = []
    matched = 0
    for line in table.splitlines():
        fields = line.split(None, 5)
        if len(fields) == 6 and Path(fields[5]).name in SUPERVISOR_COMMANDS:
            matched += 1
            if len(rows) < PROCESS_ROW_LIMIT:
                pid, ppid, state_code, elapsed, wchan, command = fields
                rows.append({"pid": int(pid), "ppid": int(ppid), "stat": state_code, "elapsed": elapsed,
                             "wchan": wchan, "command": Path(command).name})
    return {"entries": rows, "truncated": matched > len(rows)}


def _process_table() -> str:
    """Every process's state and kernel wait channel; the command name is last, so it may hold spaces."""
    # Linux procps truncates a non-final column to its default width unless one is given.
    wchan = "wchan:48=" if sys.platform.startswith("linux") else "wchan="
    return subprocess.run(["/bin/ps", "-A", "-o", f"pid=,ppid=,stat=,etime=,{wchan},comm="],
                          check=True, capture_output=True, text=True, timeout=10).stdout


def state_entries(state: Path) -> dict[str, object]:
    """Names, kinds, sizes and ages below the state root, in sorted walk order, bounded; no content is read.

    The root must be a real directory, and the same one after the walk: a symlink or a replacement
    is refused rather than listed. A subdirectory removed after its parent was listed is marked
    vanished; any other walk fault stops the listing.
    """
    now = time.time()
    entries: list[dict[str, object]] = []
    by_path: dict[str, dict[str, object]] = {}
    before = os.lstat(state)
    if not stat.S_ISDIR(before.st_mode):
        raise NotADirectoryError(errno.ENOTDIR, "state root is not a directory", str(state))

    def refuse(error: OSError) -> None:
        listed = by_path.get(str(Path(error.filename).relative_to(state))) if (
            isinstance(error, FileNotFoundError) and isinstance(error.filename, str)
            and Path(error.filename) != state and Path(error.filename).is_relative_to(state)) else None
        if listed is None:
            raise error
        listed.pop("size", None)
        listed.pop("age_seconds", None)
        listed["kind"] = "vanished"

    truncated = False
    for directory, names, files in os.walk(state, onerror=refuse):
        names.sort()
        for name in sorted(names + files):
            if len(entries) >= STATE_ENTRY_LIMIT:
                truncated = True
                break
            path = Path(directory) / name
            relative = str(path.relative_to(state))
            entry: dict[str, object]
            try:
                info = path.lstat()
            except FileNotFoundError:
                entry = {"path": relative, "kind": "vanished"}
            else:
                kind = ("directory" if stat.S_ISDIR(info.st_mode) else "symlink" if stat.S_ISLNK(info.st_mode)
                        else "file" if stat.S_ISREG(info.st_mode) else "other")
                entry = {"path": relative, "kind": kind, "size": info.st_size,
                         "age_seconds": round(now - info.st_mtime, 1)}
            entries.append(entry)
            by_path[relative] = entry
        if truncated:
            break
    after = os.lstat(state)
    if (after.st_dev, after.st_ino) != (before.st_dev, before.st_ino) or not stat.S_ISDIR(after.st_mode):
        raise RuntimeError("state root was replaced during its listing")
    return {"entries": entries, "truncated": truncated}
