"""Install and verify the exact JavaScript tool dependency tree."""

import json
import re
import shutil

from scripts.maintainability.static import runtime


def node_tools(*, install: bool) -> None:
    source = runtime.ROOT / "tools/lint"
    destination = runtime.ROOT / "bin/.lint-js"
    if install:
        destination.mkdir(parents=True, exist_ok=True)
        for name in ("package.json", "package-lock.json"):
            shutil.copyfile(source / name, destination / name)
        runtime.checked(["npm", "ci", "--prefix", str(destination), "--ignore-scripts", "--no-audit", "--no-fund"])
    for name in ("package.json", "package-lock.json"):
        if (source / name).read_bytes() != (destination / name).read_bytes():
            raise ValueError("JavaScript tool lock changed; run make tools")
    manifest: object = json.loads((source / "package.json").read_text())
    if not isinstance(manifest, dict) or not isinstance(manifest.get("dependencies"), dict):
        raise ValueError("invalid JavaScript tool dependencies")
    dependencies = manifest["dependencies"]
    for package, expected in dependencies.items():
        if not isinstance(package, str) or not re.fullmatch(r"(?:@[a-z0-9_-]+/)?[a-z0-9][a-z0-9._-]*", package):
            raise ValueError("invalid JavaScript dependency name")
        if not isinstance(expected, str) or not re.fullmatch(r"\d+\.\d+\.\d+", expected):
            raise ValueError(f"JavaScript dependency {package} requires an exact version")
        installed: object = json.loads((destination / "node_modules" / package / "package.json").read_text())
        if not isinstance(installed, dict) or installed.get("name") != package or installed.get("version") != expected:
            raise ValueError(f"JavaScript dependency {package} does not match its pin; run make tools")
    version = dependencies.get("eslint")
    if not isinstance(version, str) or not re.fullmatch(r"\d+\.\d+\.\d+", version):
        raise ValueError("ESLint requires an exact version")
    runtime.require_banner(["node", str(destination / "node_modules/eslint/bin/eslint.js"), "--version"], "v" + version)
