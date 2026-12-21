"""Owned candidate TGZ and isolated npm command sessions."""

from __future__ import annotations

from dataclasses import asdict, dataclass
import json
from pathlib import Path
import sys
import unittest
from unittest.mock import patch

from scripts.release_tests.release_fixture import FixtureTree
from scripts.acceptance.testing.resources import open_descriptors
from scripts.release_verification.candidate.observations import ArtifactObservation
from scripts.release_verification.candidate.observations import AttemptObservation
from scripts.release_verification.candidate.observations import CandidateArtifact
from scripts.release_verification.candidate.observations import WorkflowObservation
from scripts.release_verification.candidate.locator import CANDIDATE_WORKFLOW_PATH
from scripts.release_verification.candidate.inventory import MANIFEST_PATH
from scripts.release_verification.candidate.inventory import npm_package_path
from scripts.release_verification.candidate.encoding import parse_manifest
from scripts.release_verification.publication import confirmation as candidate_npm_delivery
from scripts.release_verification.publication.npm import deliver_npm
from scripts.acceptance.evidence.source import command
from scripts.acceptance.evidence.source import VerificationError
from scripts.release_verification.transport.github import ArtifactDownload
from scripts.release_verification.published.registry import NPM_REGISTRY
from scripts.release_verification.published.registry import npm_integrity
from scripts.release_verification.published.registry import npm_shasum
from scripts.release_verification.ports import ConsumerPorts
from scripts.release_tests.candidate.identity import COMMIT, VERSION
from scripts.release_tests.candidate.hosted import locator
from scripts.release_tests.candidate.distribution import manifest_bytes, payload_files
from scripts.release_tests.publication.npm.server import _FAKE_NPM


TGZ = npm_package_path(VERSION)


OLDER = "0.1.36"


OTHER_COMMIT = "e5" * 20


TOKEN_CANARY = "npm-token-canary-5b1f"


USERCONFIG_CANARY = "userconfig-canary-9c2e"


VERSIONS, METADATA, LATEST, PUBLISH = (
    "candidate-npm-versions", "candidate-npm-metadata", "candidate-npm-latest", "candidate-npm-publish")


CONFIRM_VERSIONS, CONFIRM_METADATA, CONFIRM_LATEST = (
    "candidate-npm-confirm-versions", "candidate-npm-confirm-metadata", "candidate-npm-confirm-latest")


CONFIRM_ROUND = [CONFIRM_VERSIONS, CONFIRM_METADATA, CONFIRM_LATEST]


@dataclass
class FakeClock:
    """Adapter-only elapsed time; the real child command owner keeps its native clock."""

    elapsed: float = 0
    oversleep: float = 0

    def monotonic(self) -> float:
        return self.elapsed

    def sleep(self, seconds: float) -> None:
        self.elapsed += seconds + self.oversleep


@dataclass(frozen=True)
class Fault:
    """Replace the reply of the request with this ``key`` after ``after`` matches pass, once.

    ``apply`` runs the request's effect first.
    """

    key: str
    output: str | None = None
    exit: int = 1
    apply: bool = False
    after: int = 0


def artifact(manifest: bytes, payload: Path) -> CandidateArtifact:
    """The loader's result for ``manifest`` with its payload at ``payload``; observations are inert."""
    bound = locator(b"container", manifest)
    return CandidateArtifact(
        locator=bound, manifest=parse_manifest(manifest), repository_id=1,
        workflow=WorkflowObservation(id=2, path=CANDIDATE_WORKFLOW_PATH, state="active"),
        attempt=AttemptObservation(run_id=bound.run_id, run_attempt=bound.run_attempt, workflow_id=2,
                                   head_sha=COMMIT, path=CANDIDATE_WORKFLOW_PATH, status="completed",
                                   conclusion="success"),
        artifact=ArtifactObservation(id=bound.artifact_id, name="candidate", size=1,
                                     sha256=bound.artifact_archive_sha256, run_id=bound.run_id, head_sha=COMMIT),
        container=ArtifactDownload(path=payload.parent / "container.zip", size=1,
                                   sha256=bound.artifact_archive_sha256),
        payload=payload)


class NpmDeliveryCase(unittest.TestCase):
    """A test-owned tree holding the fake ``npm``, its registry state and the candidate payload."""

    def setUp(self) -> None:
        self.descriptors = open_descriptors()
        self.addCleanup(lambda: self.assertEqual(open_descriptors(), self.descriptors))
        self.tree = FixtureTree.open(prefix="candidate-npm-delivery-test", label="candidate npm delivery fixture")
        self.addCleanup(self.tree.dispose)
        root = self.tree.root
        (root / "bin").mkdir()
        self.npm = root / "bin" / "npm"
        self.npm.write_text(_FAKE_NPM.replace("{python}", sys.executable, 1))
        self.npm.chmod(0o755)
        self.state_path, self.log_path = root / "state.json", root / "invocations.jsonl"
        self.files = payload_files()
        self.data = self.files[TGZ]
        self.manifest = manifest_bytes(self.files)
        self.payload = root / "payload"
        self.payload.mkdir()
        for name, data in {**self.files, MANIFEST_PATH: self.manifest}.items():
            (self.payload / name).write_bytes(data)
        self.receipt: dict = {"commands": []}
        self.calls: list[str] = []
        self.sleeps: list[float] = []
        self.clock = FakeClock()
        self.read_timeouts: list[int] = []
        self.round_starts: list[float] = []
        # Independent copies of each environment the edge hands the command owner, in call order.
        self.forwarded: list[dict[str, str]] = []
        # The release workflow's shape: a literal registry-scoped token in an owned userconfig and no
        # token variable.
        (root / USERCONFIG_CANARY).write_text(f"//registry.npmjs.org/:_authToken={TOKEN_CANARY}\n")
        self.environment = {
            "PATH": "/usr/bin:/bin", "FIXTURE_STATE": str(self.state_path), "FIXTURE_LOG": str(self.log_path),
            "NPM_CONFIG_USERCONFIG": str(root / USERCONFIG_CANARY),
        }
        self.save({"versions": ["0.1.32", OLDER], "packages": {OLDER: self.identity(b"older")}, "latest": OLDER,
                   "publish_version": VERSION, "publish_override": None,
                   "hide_listings": 0, "stale_latest": 0, "stale_value": OLDER, "faults": []})

    def reset(self) -> None:
        """Dispose of this case's tree through its cleanups, then open a fresh one for the next subtest."""
        self.doCleanups()
        self.setUp()

    @staticmethod
    def identity(data: bytes, **extra: object) -> dict:
        return {"integrity": npm_integrity(data), "shasum": npm_shasum(data), **extra}

    def state(self) -> dict:
        return json.loads(self.state_path.read_text())

    def save(self, state: dict) -> None:
        self.state_path.write_text(json.dumps(state))

    def edit(self, change) -> None:
        state = self.state()
        change(state)
        self.save(state)

    def fault(self, fault: Fault) -> None:
        self.edit(lambda state: state["faults"].append(asdict(fault)))

    def publish_existing(self, data: bytes, **extra: object) -> None:
        """The registry already lists the target version with ``data``'s identity and latest at it."""
        def change(state: dict) -> None:
            state["versions"].append(VERSION)
            state["packages"][VERSION] = self.identity(data, **extra)
            state["latest"] = VERSION
        self.edit(change)

    def ports(self, before=None, inject: dict[str, BaseException] | None = None) -> ConsumerPorts:
        """The canonical command owner; ``before`` may change the payload and ``inject`` replaces a child."""
        def run(receipt, name, argv, env, **options):
            self.calls.append(name)
            if name == CONFIRM_VERSIONS:
                self.round_starts.append(self.clock.elapsed)
            if name.startswith("candidate-npm-confirm"):
                self.read_timeouts.append(options["timeout"])
            self.forwarded.append(dict(env))
            if before is not None:
                before(name)
            if inject is not None and name in inject:
                failure = inject[name]

                def launch():
                    raise failure
                return self.tree.observe_operation(launch)
            return self.tree.observe_operation(lambda: command(receipt, name, argv, env, **options))

        return ConsumerPorts(run=run, which=lambda name: str(self.npm) if name == "npm" else None)

    def deliver(self, *, resume_published: bool = False, environment: dict[str, str] | None = None,
                before=None, inject=None):
        def pause(seconds):
            self.sleeps.append(seconds)
            self.clock.sleep(seconds)

        with patch.object(candidate_npm_delivery, "sleep", pause), patch.object(
                candidate_npm_delivery, "monotonic", self.clock.monotonic):
            return self.tree.observe_operation(lambda: deliver_npm(
                artifact(self.manifest, self.payload), ports=self.ports(before, inject), receipt=self.receipt,
                environment=self.environment if environment is None else environment,
                resume_published=resume_published))

    def refused(self, code: str, **kwargs) -> VerificationError:
        with self.assertRaises(VerificationError) as caught:
            self.deliver(**kwargs)
        self.assertEqual(caught.exception.code, code)
        return caught.exception

    def log(self) -> list[dict]:
        if not self.log_path.exists():
            return []
        return [json.loads(line) for line in self.log_path.read_text().splitlines()]

    def keys(self) -> list[str]:
        return [entry["key"] for entry in self.log()]

    def assert_environment_unchanged(self, environment: dict[str, str]) -> None:
        """Every child got exactly ``environment`` at the command-owner boundary, and no token variable.

        The child's own ``os.environ`` is not compared: an interpreter may add variables at startup.
        """
        self.assertEqual(len(self.forwarded), len(self.receipt["commands"]))
        self.assertEqual(len(self.forwarded), len(self.log()))
        for forwarded in self.forwarded:
            self.assertEqual(forwarded, environment)
        self.assertFalse(any(entry["token_variable"] for entry in self.log()))

    def assert_no_secret_recorded(self) -> None:
        recorded = json.dumps(self.receipt)
        self.assertNotIn(TOKEN_CANARY, recorded)
        self.assertNotIn(USERCONFIG_CANARY, recorded)
        for record in self.receipt["commands"]:
            self.assertEqual(set(record), {"name", "argv", "exit_code", "cwd"})
            self.assertEqual(record["argv"][-2:], ["--registry", NPM_REGISTRY])

    def assert_retained(self, raised: BaseException, injected: BaseException) -> None:
        """An unproven closure retains the tree; remove it only after proving no child launched for it."""
        self.assertIs(raised, injected)
        self.assertIs(self.tree.unresolved, injected)
        self.assertFalse(self.tree.dispose())
        self.assertEqual(open_descriptors(), self.descriptors)
        # Every logged child is one receipt record whose exit code its owner read after Wait; the
        # injected failure launched no child, so it added neither a log line nor a record.
        records = self.receipt["commands"]
        self.assertEqual(len(records), len(self.log()))
        self.assertTrue(all(type(record["exit_code"]) is int for record in records))
        self.tree.remove_retained()
        self.assertFalse(self.tree.root.exists())
