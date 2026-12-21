"""Keep a real flock owner alive until explicit release, with its exact natural wait."""

from contextlib import contextmanager
from pathlib import Path
import sys
import tempfile
from unittest import TestCase

from scripts.acceptance.processes.observation import wait_until
from scripts.acceptance.processes.operations import Processes
from scripts.acceptance.testing.fixture_cleanup import closing_preserving_primary
from scripts.acceptance.testing.resources import DirectoryPinOwner


# The holder takes each lock from its own open, publishes its ready marker, and
# keeps the locks until the test publishes the release marker or its bound ends.
HOLDER = """
import fcntl, os, sys, time
supervisor, ready, release = sys.argv[1:4]
held = []
for spec in sys.argv[4:]:
    name, mode = spec.split(":")
    descriptor = os.open(os.path.join(supervisor, name), os.O_RDWR | os.O_NOFOLLOW)
    fcntl.flock(descriptor, (fcntl.LOCK_EX if mode == "EX" else fcntl.LOCK_SH) | fcntl.LOCK_NB)
    held.append(descriptor)
open(ready, "x").close()
deadline = time.monotonic() + 30
while not os.path.exists(release):
    if time.monotonic() >= deadline:
        sys.exit(3)
    time.sleep(0.01)
"""


class LockHolders:
    def __init__(self, case: TestCase, prefix: str):
        self._retained = False
        self._directory = tempfile.TemporaryDirectory(prefix=prefix, delete=False)
        case.addCleanup(self._cleanup)
        self.root = Path(self._directory.name).resolve(strict=True)
        self.processes = Processes(self.root / "processes", {"PATH": "/usr/bin:/bin"}, owner=DirectoryPinOwner(case))
        self._serial = 0

    def _cleanup(self):
        if self._retained or (hasattr(self, "processes") and not self.processes.finished_naturally()):
            raise RuntimeError(f"lock fixture closure unverified, retained {self.root}")
        self._directory.cleanup()

    @contextmanager
    def hold(self, directory: Path, *specs: str, ready_timeout=10, wait_timeout=10):
        for spec in specs:
            (directory / spec.split(":")[0]).touch(mode=0o600)
        self._serial += 1
        ready = self.root / f"ready-{self._serial}"
        release = self.root / f"release-{self._serial}"
        started = []

        def close():
            if not started:
                return
            try:
                try:
                    release.touch(exist_ok=False)
                finally:
                    started[0].wait(timeout=wait_timeout)
            except BaseException:
                self._retained = True
                raise

        with closing_preserving_primary(close):
            process = self.processes.start(
                "lock-holder", [sys.executable, "-I", "-c", HOLDER, directory, ready, release, *specs],
                self.root, on_spawned=started.append,
            )
            wait_until(lambda: ready.is_file() or process.poll() is not None, ready_timeout, "lock holder entry")
            if not ready.is_file() or process.poll() is not None:
                raise AssertionError("lock holder exited before holding its locks")
            yield process
