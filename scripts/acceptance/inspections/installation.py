"""Build the four inspection tools in the owned fixture directory."""

from __future__ import annotations

from pathlib import Path
import os
from scripts.acceptance.evidence.validation import AcceptanceFailure
from scripts.acceptance.evidence.validation import require
from scripts.acceptance.processes.control.contracts import BoundedCommandError
from scripts.acceptance.processes.control.run import run_bounded_command
from scripts.acceptance.processes.environment import inherited_environment


FIXTURE_BUILD_TIMEOUT_SECONDS = 900
MAX_FIXTURE_BUILD_OUTPUT = 1024 * 1024
FIXTURE_COMMANDS = (
    ("delegate", "./internal/testutil/inspectionfixture/cmd/delegate"),
    ("delegate-run", "./internal/testutil/inspectionfixture/cmd/delegate-run"),
    ("inspection-helper", "./internal/testutil/inspectionfixture/cmd/inspection-helper"),
    ("provider", "./internal/testutil/fakeprovider/cmd/provider"),
)


def build_inspection_tools(source_root: Path, destination: Path) -> None:
    """Build the four exact fixture commands into the caller's owned installation."""
    source = Path(source_root).resolve(strict=True)
    require((source / "go.mod").is_file() and all(
        (source / package.removeprefix("./") / "main.go").is_file()
        for _name, package in FIXTURE_COMMANDS),
        "--source-root must contain go.mod and all four inspection fixture commands")
    require(all(not (destination / name).exists() and not (destination / name).is_symlink()
                for name, _package in FIXTURE_COMMANDS), "inspection fixture installation is occupied")
    environment = inherited_environment()
    environment.update(GOTOOLCHAIN="local", CGO_ENABLED="0")
    for name, package in FIXTURE_COMMANDS:
        target = destination / name
        try:
            result = run_bounded_command(
                ["go", "build", "-buildvcs=false", "-o", str(target), package], environment,
                cwd=source, timeout=FIXTURE_BUILD_TIMEOUT_SECONDS, max_output=MAX_FIXTURE_BUILD_OUTPUT,
                capture=True, capture_stderr=True)
        except BoundedCommandError as error:
            raise AcceptanceFailure("inspection fixture build failed: " + error.reason.value) from error
        require(result.exit_code == 0,
                "inspection fixture build failed with exit " + str(result.exit_code))
        require(not target.is_symlink() and target.is_file() and os.access(target, os.X_OK),
                "inspection fixture build did not install executable: " + name)
