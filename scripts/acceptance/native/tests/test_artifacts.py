"""Check baseline integrity and independent filesystem write evidence."""

import hashlib
from pathlib import Path
import tempfile
import unittest
import sys

repository_root = str(Path(__file__).resolve().parents[4])
if repository_root not in sys.path:
    sys.path.insert(0, repository_root)

from scripts.acceptance.native import workflow as gate
from scripts.acceptance.evidence.validation import AcceptanceFailure
from scripts.acceptance.native.fixtures import verify_write_artifacts
from scripts.acceptance.native.fixtures import verify_write_fixture
from scripts.acceptance.native.workspace import workspace_snapshot


class WorkspaceArtifactTests(unittest.TestCase):
    def test_codex_git_baseline_is_allowed_but_immutable(self):
        with tempfile.TemporaryDirectory(prefix="native-codex-git-unit-") as directory:
            workspace = Path(directory) / "workspace"
            workspace.mkdir()
            git_directory = workspace / ".git"
            git_directory.mkdir()
            (git_directory / "config").write_text("[core]\n")
            marker = workspace / "acceptance-marker.txt"
            nonce_file = workspace / "acceptance-write-nonce.txt"
            fixture = workspace / "acceptance-write-fixture.txt"
            ack = workspace / ".ack-proof"
            staging = workspace / "proof.staging"
            target = workspace / "acceptance-write-target.txt"
            check = workspace / "acceptance-write-check.txt"
            marker.write_bytes(b"DELEGATION-LIVE-MARKER\n")
            nonce_file.write_bytes(b"nonce\n")
            fixture.write_bytes(b"preexisting:nonce\n")
            ack.write_text("stable\n")
            staging.write_text("stable\n")

            operation = object.__new__(gate.NativeAcceptance)
            operation.provider = "codex:exec"
            operation.scenario = "write"
            operation.workspace = workspace
            operation.workspace_marker = marker
            operation.marker_bytes = marker.read_bytes()
            operation.nonce_file = nonce_file
            operation.fixture_file = fixture
            operation.target_file = target
            operation.check_file = check
            operation.nonce = "nonce"
            operation.workspace_baseline = workspace_snapshot(workspace)
            fixture.write_bytes(b"edited-fixture:nonce")
            target.write_bytes(b"edited:nonce\n")
            check.write_text(f"{hashlib.sha256(target.read_bytes()).hexdigest()}  {target.name}\n")
            operation._workspace_write_snapshot(continuation=False)

            ack.write_text("changed\n")
            with self.assertRaises(AcceptanceFailure):
                operation._workspace_write_snapshot(continuation=False)
            ack.write_text("stable\n")
            (git_directory / "config").write_text("[core]\nrepositoryformatversion = 1\n")
            with self.assertRaises(AcceptanceFailure):
                operation._workspace_write_snapshot(continuation=False)

    def test_write_oracle_requires_filesystem_digest_not_provider_prose(self):
        with tempfile.TemporaryDirectory(prefix="native-write-unit-") as directory:
            root = Path(directory)
            fixture = root / "acceptance-write-fixture.txt"
            target = root / "acceptance-write-target.txt"
            artifact = root / "acceptance-write-check.txt"
            fixture.write_bytes(b"preexisting:nonce\n")
            fixture.write_bytes(b"edited-fixture:nonce")
            verify_write_fixture("nonce", fixture)
            target.write_bytes(b"edited:nonce\n")
            digest = hashlib.sha256(target.read_bytes()).hexdigest()
            artifact.write_text(f"{digest}  {target.name}\n")
            verify_write_artifacts("nonce", target, artifact)

            artifact.write_text("I created and checked the target successfully.\n")
            with self.assertRaises(AcceptanceFailure):
                verify_write_artifacts("nonce", target, artifact)
