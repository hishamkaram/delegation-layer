"""Install and check the Go workflow analyzer using its pinned toolchain."""

import os

from scripts.maintainability.static import runtime


JACTIONLINT_VERSION = "2.4.0"


def install_jactionlint() -> None:
    environment = dict(os.environ, GOBIN=str(runtime.ROOT / "bin"), GOTOOLCHAIN="local")
    runtime.checked([str(runtime.ROOT / "scripts/tooling/retry.sh"),
                     "go", "install", f"github.com/jdx/jactionlint/v2/cmd/jactionlint@v{JACTIONLINT_VERSION}"],
                    environment=environment)


def verify_jactionlint() -> None:
    runtime.require_banner([str(runtime.ROOT / "bin/jactionlint"), "--version"], "v" + JACTIONLINT_VERSION)
