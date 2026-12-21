"""Candidate test cases own their isolated workspace and optional shared package."""

from __future__ import annotations

from pathlib import Path
import sys
import unittest

repository_root = str(Path(__file__).resolve().parents[3])
if repository_root not in sys.path:
    sys.path.insert(0, repository_root)

from scripts.release_tests.release_fixture import FixtureTree
from scripts.release_verification.candidate_install import install as install
from scripts.release_verification.host import platform_identity
from scripts.release_verification.candidate_install.contract import CandidateFiles
from scripts.release_verification.candidate_install.facts import CandidateInstallFacts
from scripts.release_verification.candidate_install.contract import CandidateInstallRequest
from scripts.release_verification.installation import BINARIES
from scripts.release_verification.receipt import new_receipt
from scripts.release_tests.candidate_install.distribution import REPO_ROOT, package_version, fake_binary, checkout_skill_digests, write_archive
from scripts.release_tests.candidate_install.children import observed_children
from scripts.release_tests.candidate_install.recording import RecordingPorts, RecordingProbe
from scripts.release_tests.candidate_install.packing import pack_checkout


REPO = "hishamkaram/delegation-layer"


TREE_PREFIX = "candidate-install-test"


TREE_LABEL = "candidate install test fixture"


class CandidateCase(unittest.TestCase):
    """Candidate files, runner parent, receipt and recording ports inside one FixtureTree."""

    tag = "v" + package_version()
    package: Path | None = None
    # The tree holding ``package``, an input of every npm child.
    pack_tree: FixtureTree | None = None
    # The tree this case's tree is created in; its cleanup would remove a retained case tree.
    containing_tree: FixtureTree | None = None

    def setUp(self) -> None:
        self.dependencies = tuple(tree for tree in (self.pack_tree, self.containing_tree) if tree is not None)
        self.require_resolved(self.dependencies)
        parent = None if self.containing_tree is None else self.containing_tree.root
        self.tree = FixtureTree.open(parent, prefix=TREE_PREFIX, label=TREE_LABEL)
        self.addCleanup(self.tree.dispose)
        self.recording = RecordingPorts(self.tree, dependencies=self.dependencies)
        self.probe = RecordingProbe()
        self.root = self.tree.root
        self.candidate = self.root / "candidate"
        self.parent = self.root / "runner"
        for directory in (self.candidate, self.parent):
            directory.mkdir()
        self.receipt = new_receipt("candidate-install", self.tag, "a" * 40)
        self.binaries = {name: fake_binary(name, self.tag[1:]) for name in BINARIES}

    def require_resolved(self, trees: tuple[FixtureTree, ...]) -> None:
        """Refuse any write or launch while one of ``trees`` holds a child whose closure is unknown."""
        for tree in trees:
            self.assertIsNone(tree.unresolved, f"{tree.label} holds an unresolved child: {tree.root}")

    def finish_workspace(self) -> None:
        """Dispose of the tree the way a successful caller would; nothing may remain."""
        self.assertTrue(self.tree.dispose())
        self.assertFalse(self.root.exists())

    def request(self, *, binaries: dict[str, bytes] | None = None, checksum: str | None = None,
                package: Path | None = None, skill: dict[str, str] | None = None,
                repo: str = REPO) -> CandidateInstallRequest:
        self.require_resolved((self.tree, *self.dependencies))
        data = self.binaries if binaries is None else binaries
        archive, checksums = write_archive(self.candidate, self.tag, data, checksum=checksum)
        return CandidateInstallRequest(
            tag=self.tag, repo=repo, installer=REPO_ROOT / "install.sh",
            files=CandidateFiles(archive, checksums, package or self.package),
            skill=tuple(sorted((checkout_skill_digests() if skill is None else skill).items())))

    def verify(self, request: CandidateInstallRequest, *, channels: tuple[str, ...],
               info: dict[str, str] | None = None) -> CandidateInstallFacts:
        """Install through the real entrypoint; ``info`` is the expected platform, the host's by default."""
        self.require_resolved((self.tree, *self.dependencies))
        layout = install.open_workspace(owner=self.tree.owner, parent=self.parent, receipt=self.receipt)
        self.layout = layout
        with observed_children(self.tree, dependencies=self.dependencies):
            return install.verify_candidate_install(
                request, ports=self.recording.ports(), probe=self.probe, receipt=self.receipt, layout=layout,
                info=platform_identity() if info is None else info, channels=channels)


class PackedCandidateCase(CandidateCase):
    """A CandidateCase whose class packs this checkout once, inside its own FixtureTree."""

    @classmethod
    def setUpClass(cls) -> None:
        cls.pack_tree = FixtureTree.open(prefix=TREE_PREFIX, label=TREE_LABEL)
        cls.addClassCleanup(cls.pack_tree.dispose)
        (cls.pack_tree.root / "pack").mkdir()
        with observed_children(cls.pack_tree):
            cls.package = pack_checkout(cls.pack_tree.root / "pack", cls.pack_tree.root)
