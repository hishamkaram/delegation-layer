"""Choose the complete environment for one acceptance child."""

from __future__ import annotations

import os
from typing import Mapping


def selected_environment(environment: Mapping[str, str], failure_type) -> dict[str, str]:
    """Copy one explicit child environment after proving every entry is launchable.

    The selection is the child's entire environment, never an overlay, so an empty
    mapping stays empty.  ``Processes.start`` calls this before any capture exists,
    so a refusal leaves nothing to clean up.  The mapping is read once: a later
    caller mutation cannot change the copy.  A refusal names the offending shape,
    never a value.
    """
    if not isinstance(environment, Mapping):
        raise failure_type("process environment must be a mapping")
    selected = dict(environment.items())
    for key, value in selected.items():
        if type(key) is not str or type(value) is not str:
            raise failure_type("process environment keys and values must be strings")
        if not key or "=" in key or "\0" in key or "\0" in value:
            raise failure_type("process environment entry is not launchable")
    return selected


def inherited_environment():
    # Each included coordinate is inherited without relocation or PATH shadowing.
    keys = {"HOME", "PATH", "USER", "LOGNAME", "SHELL", "LANG", "LC_ALL",
            "LC_CTYPE", "TZ", "TMPDIR", "XDG_CONFIG_HOME", "XDG_DATA_HOME",
            "XDG_RUNTIME_DIR", "__CF_USER_TEXT_ENCODING"}
    return {key: value for key, value in os.environ.items() if key in keys}
