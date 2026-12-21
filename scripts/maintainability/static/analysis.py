"""Run static checks over the repository's explicit Git source inventory."""

import argparse
from pathlib import Path
import subprocess
import sys

if __package__ in (None, ""):
    sys.path.insert(0, str(Path(__file__).resolve().parents[3]))

from scripts.maintainability.static import runtime
from scripts.maintainability.static.invocation import commands
from scripts.maintainability.static.inventory import batches, source_paths, workflow_paths


def execute(command: list[str]) -> int:
    result = subprocess.run(command, cwd=runtime.ROOT, check=False, timeout=600)
    if result.returncode < 0:
        raise ValueError(f"{command[0]} terminated by signal {-result.returncode}")
    return result.returncode


def run_check(check: str) -> int:
    command, language = commands(check)
    if language:
        paths = source_paths(language)
    elif check == "workflows":
        paths = workflow_paths()
    else:
        paths = [str(runtime.ROOT / ".github/workflows")]
    print(f"{check}: checking {len(paths)} explicit input paths", flush=True)
    code = 0
    for batch in batches(paths):
        code = max(code, execute(command + batch))
    return code


def main() -> int:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("check", choices=("all", "diagnostics", "python", "javascript", "shell", "workflows", "ty", "zizmor"))
    args = parser.parse_args()
    checks = {"all": ("python", "javascript", "shell", "workflows", "ty", "zizmor"),
              "diagnostics": ("ty", "zizmor")}.get(args.check, (args.check,))
    code = 0
    try:
        for check in checks:
            code = max(code, run_check(check))
    except (OSError, ValueError, subprocess.SubprocessError) as error:
        print(f"Static analysis could not complete: {error}", file=sys.stderr)
        return 2
    return code


if __name__ == "__main__":
    raise SystemExit(main())
