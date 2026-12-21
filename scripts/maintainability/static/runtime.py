"""Run pinned contributor tools from the repository root and verify their banners."""

from pathlib import Path
import subprocess


ROOT = Path(__file__).resolve().parents[3]


def checked(command: list[str], *, environment=None) -> None:
    subprocess.run(command, cwd=ROOT, env=environment, check=True, timeout=600)


def require_banner(command: list[str], expected: str) -> None:
    result = subprocess.run(command, cwd=ROOT, text=True, capture_output=True,
                            check=True, timeout=30)
    if expected not in result.stdout.splitlines():
        observed = ((result.stdout or "") + (result.stderr or "")).strip()[:200]
        raise ValueError(f"unexpected version from {command[0]}: expected {expected!r}, "
                         f"received {observed!r}; run the matching tools target")
