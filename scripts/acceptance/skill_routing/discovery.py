"""Require both Team discovery operations for a composite routing case."""

from pathlib import Path
import json
import scripts.acceptance.skill_routing.delegate_fixture as routing_fixture


class TeamDiscoveryFrontdoorMissing(ValueError):
    """A discovery-positive composite did not use both owned Delegate frontdoors."""


def require_composite_discovery(run, case):
    """The shim's existing original-argv log owns this bounded observation."""
    if not case.get("team_scenario") or case.get("external_optional") is not True:
        return
    observed = set()
    try:
        lines = (run / "fixture/agent-calls.jsonl").read_text().splitlines()
        for line in lines:
            row = json.loads(line)
            if not isinstance(row, dict) or "error" not in row or row["error"] is not None:
                continue
            argv = row.get("argv")
            if not isinstance(argv, list) or not all(isinstance(value, str) for value in argv):
                continue
            if (routing_fixture.command_name(argv) != "teams"
                    or sum(value == "--cwd" or value.startswith("--cwd=") for value in argv) != 1):
                continue
            cwd = routing_fixture.option_value(argv, "--cwd")
            if (cwd is None or not Path(cwd).is_absolute()
                    or Path(cwd).resolve(strict=False) != (run / "workspace").resolve(strict=False)):
                continue
            tail = argv[argv.index("teams") + 1:]
            if tail[:2] == ["default", "show"]:
                observed.add("default-show")
            elif tail[:1] == ["list"]:
                observed.add("list")
    except (OSError, ValueError):
        raise TeamDiscoveryFrontdoorMissing("owned Teams discovery calls were not observed") from None
    if observed != {"default-show", "list"}:
        raise TeamDiscoveryFrontdoorMissing("owned Teams discovery calls were not observed")
