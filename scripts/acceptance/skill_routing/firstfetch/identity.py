"""Interpret native initialization identities for sampling and final verification."""

from collections.abc import Mapping, Sequence
from pathlib import Path


def first_fetch_plugin(initializations: Sequence[Mapping[str, object]]) -> tuple[str, Path | None]:
    if not initializations:
        raise ValueError("first-fetch native initialization was not observed")
    sessions: set[str] = set()
    loaded_paths: set[str] = set()
    for event in initializations:
        session = event.get("session_id")
        if not isinstance(session, str) or not session:
            raise ValueError("first-fetch native initialization identity is ambiguous")
        sessions.add(session)
        plugins, errors = event.get("plugins"), event.get("plugin_errors", [])
        if not isinstance(plugins, list) or not isinstance(errors, list) or errors:
            raise ValueError("first-fetch plugin readiness is unknown or failed")
        for plugin in plugins:
            if not isinstance(plugin, dict):
                raise ValueError("first-fetch native plugin inventory is malformed")
            if plugin.get("name") == "delegation-layer":
                path = plugin.get("path")
                if not isinstance(path, str) or not Path(path).is_absolute():
                    raise ValueError("first-fetch native candidate path is unavailable")
                loaded_paths.add(path)
    if len(sessions) != 1:
        raise ValueError("first-fetch native initialization identity is ambiguous")
    if len(loaded_paths) > 1:
        raise ValueError("first-fetch native candidate identity is ambiguous")
    return next(iter(sessions)), Path(next(iter(loaded_paths))) if loaded_paths else None
