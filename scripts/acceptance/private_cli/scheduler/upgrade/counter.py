"""Count calls into the finite provider so migration cannot hide duplicate execution."""

from pathlib import Path
import shlex

from scripts.acceptance.evidence.validation import require
from scripts.acceptance.private_cli.scheduler.cases import SchedulerCase
from scripts.acceptance.private_cli.scheduler.host import SchedulerHost


def install_entry_counter(case: SchedulerCase) -> Path:
    """Instrument only this newly generated finite provider fixture, not user tools."""
    if case.lifetime.base is None:
        raise RuntimeError("upgrade provider counter lost its fixture")
    directory = case.lifetime.ownership.create("scheduler provider entry counter", case.lifetime.base / "counted-provider",
                                               case.lifetime.base).directory
    entries = directory / "entries"
    entries.write_text("")
    entries.chmod(0o600)
    script = ("#!/bin/sh\nset -eu\n"
              "for arg do\n if [ \"$arg\" = --mode ]; then\n"
              " printf '%s\\n' entry >> " + shlex.quote(str(entries)) + "\n break\n fi\ndone\n"
              "exec " + shlex.quote(str(case.fixture.provider_bin / "pi")) + " \"$@\"\n")
    wrapper = directory / "pi"
    wrapper.write_text(script)
    wrapper.chmod(0o700)
    case.lifetime.env["PATH"] = str(directory) + ":" + case.lifetime.env["PATH"]
    # Host registries copy the environment at creation; before any Start, create
    # their owner with the final finite fixture environment.
    case.service = SchedulerHost(case.lifetime, case.fixture.state, case.delegate, case.deadline)
    return entries


def entry_count(path: Path) -> int:
    require(path.stat().st_size <= 4096, "provider entry counter exceeded bound")
    lines = path.read_text().splitlines()
    require(all(line == "entry" for line in lines), "provider entry counter contains unexpected data")
    return len(lines)
