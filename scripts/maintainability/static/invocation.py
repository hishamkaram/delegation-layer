"""Select the analysis command and its required inventory for each check."""

from scripts.maintainability.static import runtime


def commands(check: str) -> tuple[list[str], str | None]:
    if check == "python":
        return [str(runtime.ROOT / "bin/lint/bin/ruff"), "check", "--no-fix", "--config", str(runtime.ROOT / "ruff.toml")], "python"
    if check == "javascript":
        return ["node", str(runtime.ROOT / "bin/.lint-js/node_modules/eslint/bin/eslint.js"),
                "--no-config-lookup", "--config", str(runtime.ROOT / "eslint.config.mjs")], "javascript"
    if check == "shell":
        return [str(runtime.ROOT / "bin/shellcheck")], "shell"
    if check == "workflows":
        return [str(runtime.ROOT / "bin/jactionlint"), "--profile", "correctness", "--no-online",
                "--no-ignores", "--no-baseline", "--strict-exit",
                "--shellcheck", str(runtime.ROOT / "bin/shellcheck"), "--pyflakes="], None
    if check == "ty":
        return [str(runtime.ROOT / "bin/diagnostics/bin/ty"), "check", "--config-file", str(runtime.ROOT / "ty.toml")], "python"
    if check == "zizmor":
        return [str(runtime.ROOT / "bin/diagnostics/bin/zizmor"), "--offline", "--persona", "regular",
                "--strict-collection", "--no-config", "--no-ignores"], None
    raise ValueError(f"unknown static check {check}")
