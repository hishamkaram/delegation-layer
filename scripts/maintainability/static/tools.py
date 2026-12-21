"""Install and verify the pinned repository-local static-analysis tools."""

import argparse
from pathlib import Path
import subprocess
import sys
import tarfile

if __package__ in (None, ""):
    sys.path.insert(0, str(Path(__file__).resolve().parents[3]))

from scripts.maintainability.static import runtime
from scripts.maintainability.static.jactionlint import install_jactionlint, verify_jactionlint
from scripts.maintainability.static.node import node_tools
from scripts.maintainability.static.python import python_tools
from scripts.maintainability.static.shellcheck import install_shellcheck, verify_shellcheck


def main() -> int:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("action", choices=("install", "verify"))
    parser.add_argument("--diagnostic", action="store_true")
    args = parser.parse_args()
    install = args.action == "install"
    try:
        (runtime.ROOT / "bin").mkdir(exist_ok=True)
        if args.diagnostic:
            python_tools("diagnostics", install=install)
        else:
            if install:
                install_shellcheck()
                install_jactionlint()
            python_tools("lint", install=install)
            python_tools("diagnostics", install=install)
            node_tools(install=install)
            verify_shellcheck()
            verify_jactionlint()
    except (OSError, ValueError, subprocess.SubprocessError, tarfile.TarError) as error:
        print(f"Static analysis tools {args.action} failed: {error}", file=sys.stderr)
        return 1
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
