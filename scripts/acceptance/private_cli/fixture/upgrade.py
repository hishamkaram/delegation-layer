"""Count nonce-marked Pi turns independently of preflight and guardian launch totals."""

from collections.abc import Mapping, Sequence
from pathlib import Path
import re

from scripts.acceptance.directories.policy import require
from scripts.acceptance.evidence.files import path_present, write_bytes


def write_probe_brief(path: Path, lease_nonce: str, *, wait: bool = False) -> Path:
    require(re.fullmatch(r"[a-f0-9]{32}", lease_nonce), "invalid upgrade probe nonce")
    text = "DELEGATE_PRIVATE_UPGRADE_PROBE:" + lease_nonce + "\n"
    if wait:
        text += "DELEGATE_PRIVATE_UPGRADE_WAIT\n"
    write_bytes(path, text.encode("ascii"))
    return path


def require_probe_launches(gate: Path, lease_nonce: str,
                           *expected_launches: Sequence[Mapping[str, object]]) -> tuple[int, ...]:
    """Require one observed invocation per expected task, in order, and none for any other marked prompt."""
    log = gate.with_name(gate.name + ".upgrade-launches")
    if not expected_launches:
        require(not path_present(log), "a refused upgrade probe reached the provider")
        return ()
    require(not log.is_symlink() and log.is_file(), "upgrade probe launch evidence is missing or unsafe")
    bound = 64 * len(expected_launches)
    with log.open("rb") as source:
        content = source.read(bound + 1)
    rows = content.splitlines(keepends=True)
    require(len(content) <= bound and len(rows) == len(expected_launches), "unexpected upgrade probe invocation count")
    pids = []
    for row, launches in zip(rows, expected_launches, strict=True):
        observed = re.fullmatch(rb"([a-f0-9]{32})\t([1-9][0-9]*)\n", row)
        if observed is None or observed[1].decode("ascii") != lease_nonce:
            raise RuntimeError("upgrade probe invocation did not match its nonce")
        pid = int(observed[2])
        require(pid > 1 and sum(launch.get("pid") == pid for launch in launches) == 1,
                "upgrade probe did not match exactly one registered launch")
        pids.append(pid)
    return tuple(pids)
