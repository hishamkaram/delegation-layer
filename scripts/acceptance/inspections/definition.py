"""Project the exact installed fixture binding from its launch coordinates."""

from __future__ import annotations

from pathlib import Path
from scripts.acceptance.evidence.encoding import canonical_go_json
from scripts.acceptance.evidence.digests import sha


def fixture_inspection_binding(helper: Path, helper_config: Path, workspace: Path,
                               environment: dict[str, str], runner: Path,
                               supervisor: dict[str, object]) -> dict[str, object]:
    """Build the expected fixture inspection binding independently of journals."""
    helper = Path(helper).resolve()
    helper_config = Path(helper_config).resolve()
    workspace = Path(workspace).resolve()
    runner = Path(runner).resolve()
    definition = {
        "revision": "inspection-fixture-v1",
        "executable": str(helper),
        "executable_sha256": "",
        "arguments": [str(helper_config)],
        "directory": str(workspace),
        "environment": [key + "=" + environment[key] for key in sorted(environment)],
        "output_limit": 1 << 20,
    }
    return {
        "definition_revision": "inspection-fixture-v1",
        "definition_sha256": sha(canonical_go_json(definition)),
        "helper_executable": str(helper),
        "worker_executable": str(runner),
        "executable_identity": "installed-path-v1",
        "runner_ownership": "custom",
        "worker_exit_proof": "guardian-wait-v1",
        "environment": [key + "=" + environment[key] for key in sorted(environment)],
        "environment_recorded": True,
        "supervisor": supervisor,
    }
