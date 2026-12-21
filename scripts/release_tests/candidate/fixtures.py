"""Owned hosted artifact case with isolated destinations and observed children."""

from __future__ import annotations

import json
from pathlib import Path
import sys
import unittest
from unittest.mock import patch

if __package__ in (None, ""):
    sys.path.insert(0, str(Path(__file__).resolve().parents[3]))

from scripts.release_tests.release_fixture import FixtureTree
from scripts.acceptance.testing.resources import open_descriptors
from scripts.acceptance.evidence.digests import sha
from scripts.release_verification.candidate import artifact as candidate_artifact
from scripts.release_verification.transport import github
from scripts.release_verification.candidate.observations import CandidateArtifact
from scripts.release_verification.candidate.artifact import load_candidate_artifact
from scripts.release_verification.candidate.locator import CandidateLocator
from scripts.acceptance.evidence.source import VerificationError
from scripts.release_tests.transport.fixture import ObservedGitHubClient
from scripts.release_tests.candidate.hosted import _FAKE_GH, locator, metadata, ENDPOINTS, DOWNLOAD, Served
from scripts.release_tests.candidate.distribution import payload_files, manifest_bytes
from scripts.release_tests.candidate.container import Member, members, write_zip, ReadSpy


class CandidateArtifactCase(unittest.TestCase):
    """A test-owned tree with a fake ``gh`` and fresh destinations for each load."""

    def setUp(self):
        descriptors = open_descriptors()
        self.addCleanup(lambda: self.assertEqual(open_descriptors(), descriptors))
        self.tree = FixtureTree.open(prefix="candidate-artifact-test", label="candidate artifact fixture")
        self.addCleanup(self.tree.dispose)
        self.root = self.tree.root
        (self.root / "bin").mkdir()
        gh = self.root / "bin" / "gh"
        gh.write_text(_FAKE_GH.replace("{python}", sys.executable))
        gh.chmod(0o755)
        self.log_path, self.routes_path = self.root / "invocations.jsonl", self.root / "routes.json"
        self.launched: list[list[str]] = []
        self.loads = 0

    def serve(self, entries: list[Member] | None = None, *, files: dict[str, bytes] | None = None,
              manifest: bytes | None = None, change=None, **zip_options) -> Served:
        """Write the container, then route metadata, edited by ``change``, to it."""
        files = payload_files() if files is None else files
        manifest = manifest_bytes(files) if manifest is None else manifest
        container = self.root / f"served-{len(list(self.root.glob('served-*')))}.zip"
        data = write_zip(container, members(files, manifest) if entries is None else entries, **zip_options)
        replies = metadata(len(data), sha(data))
        if change is not None:
            change(replies)
        routes: dict[str, dict[str, object]] = {ENDPOINTS[kind]: {"json": reply} for kind, reply in replies.items()}
        routes[DOWNLOAD] = {"file": str(container)}
        self.routes_path.write_text(json.dumps(routes))
        return Served(container, locator(data, manifest), files, manifest)

    def replace_container(self, served: Served, data: bytes) -> Served:
        """Serve ``data`` instead, with metadata and a locator that describe it exactly."""
        served.container.unlink()
        served.container.write_bytes(data)
        routes = json.loads(self.routes_path.read_text())
        artifact = routes[ENDPOINTS["artifact"]]["json"]
        artifact.update(size_in_bytes=len(data), digest="sha256:" + sha(data))
        self.routes_path.write_text(json.dumps(routes))
        return Served(served.container, locator(data, served.manifest), served.files, served.manifest)

    def destinations(self) -> tuple[Path, Path]:
        self.loads += 1
        case = self.root / f"load-{self.loads}"
        (case / "payload").mkdir(parents=True)
        return case / "container.zip", case / "payload"

    def load(self, target: CandidateLocator, *, container: Path | None = None,
             payload: Path | None = None) -> CandidateArtifact:
        """Run the real loader through the canonical GitHub client and record every child."""
        if container is None or payload is None:
            container, payload = self.destinations()
        environment = {"PATH": str(self.root / "bin"), "FIXTURE_LOG": str(self.log_path),
                       "FIXTURE_ROUTES": str(self.routes_path), "GH_TOKEN": "private-canary"}
        client = ObservedGitHubClient({"commands": []}, environment, self.tree)
        real = github.run_bounded_command

        def launch(argv, *arguments, **options):
            self.launched.append(list(argv))
            return real(argv, *arguments, **options)

        with patch.object(github, "run_bounded_command", side_effect=launch):
            return load_candidate_artifact(client, target.artifact_id, repository=target.repository,
                                           container=container, payload=payload)

    def refused(self, code: str, target: CandidateLocator, **destinations: Path) -> VerificationError:
        with self.assertRaises(VerificationError) as caught:
            self.load(target, **destinations)
        self.assertEqual(caught.exception.code, code)
        return caught.exception

    def requested(self) -> list[str]:
        if not self.log_path.exists():
            return []
        return [json.loads(line)["endpoint"] for line in self.log_path.read_text().splitlines()]

    def assert_only_github_children(self) -> None:
        self.assertTrue(self.launched)
        for argv in self.launched:
            self.assertEqual(argv[:2], ["gh", "api"])
            self.assertIn(argv[3], {"GET"})

    def payload_names(self) -> list[str]:
        return sorted(child.name for child in (self.root / f"load-{self.loads}" / "payload").iterdir())

    def spy_reads(self, reads: list[int]):
        """Record each read the loader forwards to its own opened container file."""
        def opened(path, mode="r", *, opener=None):
            return ReadSpy(open(path, mode, opener=opener), reads)

        return patch.object(candidate_artifact, "open", side_effect=opened, create=True)
