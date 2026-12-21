"""Pin a fixture's readiness challenge to one directly owned Python child and its control pipe."""

from contextlib import contextmanager
from pathlib import Path
import re
import select
import subprocess
import sys
import tempfile
from collections.abc import Generator

from internal.lifetime.testsupport.interruption import DRIVER
from scripts.acceptance.testing.fixture_cleanup import closing_preserving_primary


@contextmanager
def evidence() -> Generator[Path, None, None]:
    temporary = tempfile.TemporaryDirectory(prefix="driver-interrupt-", delete=False)
    output = Path(temporary.name) / "receipt.json"
    try:
        yield output
    finally:
        if output.with_suffix(".unjoined").exists():
            raise RuntimeError(f"test child closure unverified, retained {output.parent}")
        temporary.cleanup()


@contextmanager
def launch(output: Path, role: str, scenario: str | None = None) -> Generator[subprocess.Popen[str], None, None]:
    if role == "cleanup-child" and scenario is None:
        arguments = [role]
    elif scenario in ("ordinary", "refused") and role in ("body", "success-cleanup", "error-cleanup", "outer-cleanup"):
        arguments = [str(output), scenario, role]
    else:
        raise ValueError("invalid driver fixture invocation")
    child = subprocess.Popen(
        [sys.executable, "-u", "-m", DRIVER, *arguments],
        stdin=subprocess.PIPE, stdout=subprocess.PIPE, stderr=subprocess.PIPE, text=True,
    )

    def close():
        try:
            # On aborted setup EOF is a refusal, never a signal trigger.
            if child.returncode is None:
                child.communicate(timeout=30)
            child.wait(timeout=15)
        except (OSError, subprocess.SubprocessError):
            output.with_suffix(".unjoined").write_text(f"{role} {child.pid}\n")
            raise
        finally:
            for stream in (child.stdin, child.stdout, child.stderr):
                if stream is not None:
                    stream.close()

    with closing_preserving_primary(close):
        yield child


def read_status(child: subprocess.Popen[str]) -> str:
    if child.stdout is None or not select.select([child.stdout], [], [], 15)[0]:
        raise TimeoutError("owned child readiness timed out")
    return child.stdout.readline(256).rstrip("\n")


def readiness(child: subprocess.Popen[str], role: str) -> str:
    line = read_status(child)
    if not re.fullmatch(rf"ready {re.escape(role)} {child.pid} [a-f0-9]{{32}}", line):
        raise RuntimeError(f"unexpected {role} readiness")
    return line


def trigger(child: subprocess.Popen[str], challenge: str, action: str):
    if child.stdin is None or child.poll() is not None:
        raise RuntimeError("owned fixture input unavailable")
    child.stdin.write(f"{challenge} {action}\n")
    child.stdin.flush()
