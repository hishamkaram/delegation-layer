"""Install hash-pinned Python tools and require their declared versions."""

import json
from pathlib import Path
import re
import subprocess
import sys

from scripts.maintainability.static import runtime


def requirement_version(requirements: Path, package: str) -> str:
    for line in requirements.read_text().splitlines():
        match = re.fullmatch(re.escape(package) + r"==([0-9.]+) \\", line)
        if match:
            return match[1]
    raise ValueError(f"missing exact {package} pin in {requirements}")


def require_ty_version(executable: Path, expected: str) -> None:
    result = subprocess.run([str(executable), "version", "--output-format", "json"],
                            cwd=runtime.ROOT, text=True, capture_output=True, check=True, timeout=30)
    version: object = json.loads(result.stdout)
    if not isinstance(version, dict) or version.get("version") != expected:
        observed = result.stdout.strip()[:200]
        raise ValueError(f"unexpected ty version: expected {expected!r}, received {observed!r}; "
                         "run make diagnostic-tools")


def python_tools(group: str, *, install: bool) -> None:
    requirements = runtime.ROOT / "tools" / group / "requirements.txt"
    environment = runtime.ROOT / "bin" / group
    if install:
        runtime.checked([sys.executable, "-m", "venv", str(environment)])
        runtime.checked([str(runtime.ROOT / "scripts/tooling/retry.sh"),
                 str(environment / "bin/python"), "-m", "pip", "install",
                 "--disable-pip-version-check", "--only-binary=:all:", "--require-hashes",
                 "-r", str(requirements)])
    packages = ("ruff",) if group == "lint" else ("ty", "zizmor")
    for package in packages:
        expected = requirement_version(requirements, package)
        executable = environment / "bin" / package
        if package == "ty":
            require_ty_version(executable, expected)
        else:
            runtime.require_banner([str(executable), "--version"], package + " " + expected)
