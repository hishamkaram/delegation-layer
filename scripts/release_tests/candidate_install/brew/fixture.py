"""Candidate Homebrew session with recorded commands and real fixture children."""

from __future__ import annotations

from pathlib import Path
import hashlib
import json
import shutil
import unittest
from unittest import mock

from scripts.release_tests.release_fixture import FixtureTree
from scripts.release_verification.candidate_install import install as install
from scripts.release_verification.published import freshness as published_homebrew
from scripts.release_verification.candidate_install.brew import observe_brew_install
from scripts.release_verification.candidate_install.contract import CandidateFiles
from scripts.release_verification.candidate_install.contract import CandidateInstallRequest
from scripts.acceptance.evidence.source import command
from scripts.release_verification.installation import BINARIES
from scripts.acceptance.evidence.source import VerificationError
from scripts.release_verification.receipt import new_receipt
from scripts.release_verification.published.prefixes import homebrew_prefixes
from scripts.release_verification.ports import ConsumerPorts
from scripts.release_tests.candidate_install.fixtures import REPO
from scripts.release_tests.candidate_install.distribution import REPO_ROOT, fake_binary, write_archive
from scripts.release_tests.candidate_install.recording import SECRET, RecordingProbe


VERSION = "9.8.7"


TAG = "v" + VERSION


DARWIN = {"os": "Darwin", "kernel": "24.0.0", "arch": "arm64"}


LINUX = {"os": "Linux", "kernel": "6.8.0", "arch": "amd64"}


UNSUPPORTED = {"os": "FreeBSD", "kernel": "14.1", "arch": "amd64"}


FORMULA = b'class DelegationLayer < Formula\n  url "https://example.invalid/unpublished.tar.gz"\nend\n'


# Current Homebrew advertises ``trust`` and refuses an untrusted tap formula; legacy Brew lacks the command.
CURRENT_COMMANDS = b"cache\ncommands\ninfo\ninstall\ntap-new\ntest\ntrust\nuntrust\n"


LEGACY_COMMANDS = b"cache\ncommands\ninfo\ninstall\ntap-new\ntest\n"


class BrewPorts:
    """``brew`` children are fakes keyed by command name; every other child really runs.

    Every child failure reaches the fixture tree, which alone decides whether to retain it.
    """

    def __init__(self, case: BrewCase):
        self.case = case
        self.calls: list[tuple[str, list[str], dict[str, str]]] = []
        self.overrides: dict = {}
        self.execute = command

    def run(self, receipt, name, argv, env, *, capture=False, capture_stderr=False, timeout=30, cwd=None):
        self.calls.append((name, list(argv), dict(env)))

        def child() -> bytes:
            if not name.startswith(("homebrew-", "candidate-brew-")):
                return self.execute(receipt, name, argv, env, capture=capture, capture_stderr=capture_stderr,
                                    timeout=timeout, cwd=cwd)
            receipt["commands"].append({"name": name, "argv": argv, "exit_code": 0})
            handler = self.overrides.get(name) or getattr(self.case, "brew_" + name.replace("-", "_"), None)
            if handler is None:
                raise AssertionError("unmodelled brew child: " + name)
            return handler(argv, env)

        return self.case.tree.observe_operation(child)

    def names(self) -> list[str]:
        return [name for name, _argv, _env in self.calls]

    def ports(self) -> ConsumerPorts:
        return ConsumerPorts(run=self.run, which={"brew": str(self.case.brew)}.get,
                             inherited={"GH_TOKEN": SECRET, "SSL_CERT_FILE": "/etc/ssl/cert.pem",
                                        "HOMEBREW_NO_INSTALL_FROM_API": "1"})

    def brew_calls(self) -> list[tuple[str, list[str], dict[str, str]]]:
        return [call for call in self.calls if call[0].startswith(("homebrew-", "candidate-brew-"))]


class BrewCase(unittest.TestCase):
    def setUp(self) -> None:
        self.tree = FixtureTree.open(prefix="candidate-brew-test", label="candidate brew test fixture")
        self.addCleanup(self.tree.dispose)
        root = self.tree.root
        self.prefix = root / "homebrew"
        self.keg = self.prefix / "Cellar" / "delegation-layer" / VERSION
        self.tap_dir = self.prefix / "Library" / "Taps" / "candidate"
        self.outside = root / "outside"
        for directory in (root / "candidate", root / "runner", self.prefix / "bin", self.outside):
            directory.mkdir(parents=True)
        self.brew = self.prefix / "bin" / "brew"
        self.brew.write_bytes(b"#!/bin/sh\nexit 97\n")
        self.binaries = {name: fake_binary(name, VERSION) for name in BINARIES}
        self.archive, _checksums = write_archive(root / "candidate", TAG, self.binaries)
        self.formula = root / "candidate" / "delegation-layer.rb"
        self.formula.write_bytes(FORMULA)
        self.receipt = new_receipt("candidate-install", TAG, "a" * 40)
        self.layout = install.open_workspace(owner=self.tree.owner, parent=root / "runner", receipt=self.receipt)
        self.recording = BrewPorts(self)
        self.probe = RecordingProbe()
        self.commands = CURRENT_COMMANDS
        self.trusted: dict[str, set[str]] = {}  # private HOME -> exactly granted formula specs
        # Only the prefix value moves into the tree; which OS has a prefix stays the real policy.
        patch = mock.patch.object(published_homebrew, "homebrew_prefixes",
                                  lambda os_name: (str(self.prefix),) if homebrew_prefixes(os_name) else ())
        patch.start()
        self.addCleanup(patch.stop)

    def request(self, *, binaries: dict[str, bytes] | None = None) -> CandidateInstallRequest:
        return CandidateInstallRequest(
            tag=TAG, repo=REPO, installer=REPO_ROOT / "install.sh",
            files=CandidateFiles(self.archive, formula=self.formula),
            skill=())

    def observe(self, request: CandidateInstallRequest | None = None):
        return observe_brew_install(request or self.request(), ports=self.recording.ports(), probe=self.probe,
                                    receipt=self.receipt, layout=self.layout, info=DARWIN)

    def assertCode(self, code: str, request: CandidateInstallRequest | None = None) -> None:
        with self.assertRaises(VerificationError) as caught:
            self.observe(request)
        self.assertEqual(caught.exception.code, code)

    def tearDown_case(self) -> None:
        """Give each subtest a fresh workspace and tap; the fixture tree still owns all of it.

        A child the tree holds unresolved may still use the tap, so nothing is reset beneath it.
        """
        self.assertIsNone(self.tree.unresolved, "no reset beneath an unresolved child")
        self.recording = BrewPorts(self)
        self.receipt = new_receipt("candidate-install", TAG, "a" * 40)
        self.layout = install.open_workspace(owner=self.tree.owner, parent=self.tree.root / "runner",
                                             receipt=self.receipt)
        if self.tap_dir.exists():
            shutil.rmtree(self.tap_dir)

    def cache_file(self, env) -> Path:
        return Path(env["HOMEBREW_CACHE"]) / "downloads" / f"0123--delegation-layer-{VERSION}.tar.gz"

    def brew_homebrew_prefix(self, argv, env):
        return f"{self.prefix}\n".encode()

    def brew_homebrew_taps(self, argv, env):
        return b""

    def brew_homebrew_installed(self, argv, env):
        return b"git\n"

    def brew_candidate_brew_commands(self, argv, env):
        return self.commands

    def brew_candidate_brew_trust(self, argv, env):
        if (self.tap_dir / "Formula" / "delegation-layer.rb").read_bytes() != FORMULA:
            raise VerificationError("command_failed", "candidate-brew-trust")
        self.trusted.setdefault(env["HOME"], set()).add(argv[-1])
        return b""

    def brew_candidate_brew_test(self, argv, env):
        return b""

    def brew_candidate_brew_tap_new(self, argv, env):
        self.tap_dir.mkdir(parents=True)
        return b""

    def brew_candidate_brew_tap_repository(self, argv, env):
        return f"{self.tap_dir}\n".encode()

    def brew_candidate_brew_cache_path(self, argv, env):
        if b"trust" in self.commands.split() and argv[-1] not in self.trusted.get(env["HOME"], ()):
            raise VerificationError("command_failed", "candidate-brew-cache-path")  # untrusted tap formula
        return f"{self.cache_file(env)}\n".encode()

    def brew_candidate_brew_install(self, argv, env):
        if self.cache_file(env).read_bytes() != self.archive.read_bytes():
            raise VerificationError("command_failed", "candidate-brew-install")
        for name, data in self.binaries.items():
            path = self.keg / ("libexec" if name in ("pueue", "pueued") else "bin") / name
            path.parent.mkdir(parents=True, exist_ok=True)
            path.write_bytes(data)
            path.chmod(0o755)
        libexec = self.keg / "libexec"
        original = self.archive.read_bytes()
        (libexec / self.archive.name).write_bytes(original)
        (libexec / "delegate-release.json").write_text(json.dumps({
            "archive": self.archive.name, "version": VERSION, "sha256": hashlib.sha256(original).hexdigest()}))
        (self.prefix / "opt").mkdir(exist_ok=True)
        for link, target in ((self.prefix / "opt" / "delegation-layer", self.keg),
                             (self.prefix / "bin" / "delegate", self.keg / "bin" / "delegate")):
            link.unlink(missing_ok=True)
            link.symlink_to(target)
        return b""

    def brew_candidate_brew_info(self, argv, env):
        tap = argv[-1].rsplit("/", 1)[0]
        return json.dumps({"formulae": [{"name": "delegation-layer", "tap": tap, "versions": {"stable": VERSION},
                                         "installed": [{"version": VERSION}]}]}).encode()

    def brew_candidate_brew_keg(self, argv, env):
        return f"{self.prefix / 'opt' / 'delegation-layer'}\n".encode()
