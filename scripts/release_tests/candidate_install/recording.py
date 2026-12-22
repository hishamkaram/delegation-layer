"""Bounded command and bootstrap probes for offline candidate tests."""

from __future__ import annotations

from collections.abc import Callable
from dataclasses import dataclass
from functools import partial
from pathlib import Path
import shutil

from scripts.release_tests.candidate_install import accepted as fx
from scripts.release_tests.release_fixture import FixtureTree
from scripts.release_verification.candidate_install.probe import BootstrapObservation
from scripts.release_verification.candidate_install.probe import BootstrapTarget
from scripts.release_verification.installation import InstalledExecutables
from scripts.acceptance.evidence.source import command
from scripts.release_verification.ports import ConsumerPorts


SECRET = "candidate-install-test-secret-must-not-leak"


@dataclass
class Call:
    name: str
    argv: tuple[str, ...]
    env: dict[str, str]
    cwd: Path | None


class RecordingPorts:
    """Bounded commands behind ConsumerPorts.run, recorded; closure failures reach the fixture.

    ``dependencies`` are the other trees a port child reads from or is contained by. The ``after``
    hook may mutate their files, so it never runs while any of these trees holds an unresolved child.
    """

    def __init__(self, tree: FixtureTree, *, missing: frozenset[str] = frozenset(),
                 after: Callable[[str], None] | None = None, execute=command,
                 dependencies: tuple[FixtureTree, ...] = ()):
        self.tree = tree
        self.dependencies = dependencies
        self.calls: list[Call] = []
        self.missing = missing
        self.after = after
        self.execute = execute

    def which(self, name: str) -> str | None:
        return None if name in self.missing else shutil.which(name)

    def run(self, receipt: dict, name: str, argv: list[str], env: dict[str, str], *,
            capture: bool = False, capture_stderr: bool = False, timeout: float = 30,
            cwd: Path | None = None) -> bytes:
        self.calls.append(Call(name, tuple(argv), dict(env), cwd))
        try:
            return self.tree.observe_operation(
                partial(self.execute, receipt, name, argv, env, capture=capture, capture_stderr=capture_stderr,
                        timeout=timeout, cwd=cwd),
                dependencies=self.dependencies)
        finally:
            if self.after is not None and all(tree.unresolved is None for tree in (self.tree, *self.dependencies)):
                self.after(name)

    def ports(self) -> ConsumerPorts:
        return ConsumerPorts(
            run=self.run, which=self.which,
            inherited={"GH_TOKEN": SECRET, "NPM_TOKEN": SECRET, "SSL_CERT_FILE": "/etc/ssl/cert.pem"})


def accepted_bootstrap(target: BootstrapTarget) -> BootstrapObservation:
    """The accepted turn of exactly the target's expected binaries."""
    if target.homebrew_version is not None:
        folder = Path("/fixture/home/.local/share/delegation-layer/installations/homebrew/releases")
        runtime = folder / (target.homebrew_version + "-candidate")
        return fx.bootstrap(InstalledExecutables(target.delegate, runtime / "delegate-run",
                                                runtime / "pueue", runtime / "pueued"))
    return fx.bootstrap(target.binaries)


class RecordingProbe:
    """A unit-isolation BootstrapProbe: records each target, then returns ``observe(target)``.

    It stands in only for the installed fixture turn that InstalledBootstrapProbe runs;
    the version-only fake binaries cannot run that turn.
    """

    def __init__(self, observe: Callable[[BootstrapTarget], BootstrapObservation] = accepted_bootstrap):
        self.targets: list[BootstrapTarget] = []
        self.observe = observe

    def __call__(self, target: BootstrapTarget) -> BootstrapObservation:
        self.targets.append(target)
        return self.observe(target)
