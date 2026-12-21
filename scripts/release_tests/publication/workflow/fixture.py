"""Observe the exact publish step through a recording interpreter."""

import os

from scripts.release_tests.release_fixture import FixtureTree
from scripts.acceptance.processes.control.run import run_bounded_command
from scripts.release_tests.publication.workflow.steps import WORKFLOWS, workflow_step, PUBLISH_STEP, step_script


def run_publish_step(tree: FixtureTree, environment: dict[str, str]) -> tuple[int, list[str], bool]:
    """Run the extracted publication step over a recording `python3`; return exit, argv and output-dir state.

    Every file lives under the caller's tree, which observes the step's original child failure.
    """
    source = (WORKFLOWS / "release.yml").read_text(encoding="utf-8")
    script = step_script(workflow_step(source, PUBLISH_STEP))
    root = tree.root
    fake_bin, runner, record = root / "bin", root / "runner", root / "python-argv"
    fake_bin.mkdir()
    runner.mkdir()
    python = fake_bin / "python3"
    python.write_text(f'#!/bin/sh\nprintf "%s\\n" "$@" > "{record}"\n', encoding="utf-8")
    python.chmod(0o755)
    env = {"PATH": str(fake_bin) + os.pathsep + os.defpath, "RUNNER_TEMP": str(runner), **environment}
    result = tree.observe_operation(lambda: run_bounded_command(
        ["/bin/bash", "-euo", "pipefail", "-c", script], env, max_output=4096, capture=True, timeout=10,
        cwd=root))
    argv = record.read_text(encoding="utf-8").splitlines() if record.exists() else []
    return result.exit_code, [item.replace(str(runner), "${RUNNER_TEMP}") for item in argv], (
        runner / "distribution-publication").exists()
