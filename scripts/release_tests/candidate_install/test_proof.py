"""One full installation through the real shell installer and a locally served candidate."""

from __future__ import annotations

from collections.abc import Callable
import contextlib
import io
import json
import os
import shutil
import tarfile
from pathlib import Path
import sys
import unittest
from unittest import mock

repository_root = str(Path(__file__).resolve().parents[3])
if repository_root not in sys.path:
    sys.path.insert(0, repository_root)

from scripts.release_tests.candidate_install.distribution import REPO_ROOT
from scripts.acceptance.evidence.digests import sha
from scripts.acceptance.processes.control.contracts import BoundedCommandError
from scripts.acceptance.processes.control.contracts import CommandFailure
from scripts.release_verification.candidate_install import proof as app
from scripts.release_verification.candidate_install import admission as proof_input
from scripts.release_verification.candidate_install import binding as installer
from scripts.release_verification.candidate_install.setup import CandidateSetup
from scripts.release_verification import cleanup as cleanup
from scripts.acceptance.evidence import source as commands
from scripts.release_verification.transport import github
from scripts.release_verification.host import platform_identity
from scripts.release_verification.candidate_install.channels import InstallChannel
from scripts.release_verification.candidate.inventory import CHECKSUMS_PATH
from scripts.release_verification.candidate.inventory import ArtifactKind
from scripts.release_verification.candidate.inventory import expected_inventory
from scripts.release_verification.candidate.encoding import parse_manifest
from scripts.acceptance.evidence.source import command
from scripts.release_verification.installation import BINARIES
from scripts.release_verification.contract import expected_archive
from scripts.release_verification.ports import ConsumerPorts
from scripts.release_tests.candidate.identity import ARTIFACT_ID, VERSION
from scripts.release_tests.candidate.hosted import DOWNLOAD, ENDPOINTS
from scripts.release_tests.candidate.fixtures import CandidateArtifactCase
from scripts.release_tests.candidate.distribution import manifest_bytes, payload_files
from scripts.release_tests.candidate_install.recording import RecordingProbe
from scripts.release_tests.candidate_install.distribution import fake_binary
from scripts.release_tests.candidate_install.children import observed_children
from scripts.release_tests.fault import ChildFault, settle_retained
from scripts.release_tests.source_fixtures import SourceRepository


def host_archive(binaries: dict[str, bytes]) -> bytes:
    """A release-shaped gzip tar of the four binaries, as the candidate build ships it."""
    output = io.BytesIO()
    with tarfile.open(fileobj=output, mode="w:gz") as bundle:
        for name, data in binaries.items():
            member = tarfile.TarInfo(name)
            member.size, member.mode = len(data), 0o755
            bundle.addfile(member, io.BytesIO(data))
    return output.getvalue()


class FullFlowTests(CandidateArtifactCase):
    """One finite shell-channel run: served candidate, committed install.sh, real installer children.

    The source commit carries install.sh; HEAD, the executing harness, is a later
    commit; the manifest records a third, build harness fingerprint.
    """

    def setUp(self) -> None:
        super().setUp()
        self.repository = SourceRepository(self.tree, "checkout")
        self.source_commit = self.repository.commit(
            {"install.sh": (REPO_ROOT / "install.sh").read_bytes()}, "source")
        self.head = self.source_commit
        info = platform_identity()
        archive_name = expected_archive(info, "v" + VERSION)
        archives = {path: host_archive({name: fake_binary(name, VERSION) for name in BINARIES})
                    if path == archive_name else f"{path} other platform\n".encode()
                    for path, kind, _os, _arch in expected_inventory(VERSION) if kind is ArtifactKind.ARCHIVE}
        checksums = "".join(f"{sha(data)}  {path}\n" for path, data in sorted(archives.items())).encode()
        files = payload_files(**archives, **{CHECKSUMS_PATH: checksums})
        manifest = manifest_bytes(files, commit=self.source_commit)

        def head_sha(replies: dict) -> None:
            replies["artifact"]["workflow_run"]["head_sha"] = self.source_commit
            replies["attempt"]["head_sha"] = self.source_commit

        self.served = self.serve(files=files, manifest=manifest, change=head_sha)
        self.manifest = parse_manifest(manifest)
        self.output = self.root / "output"
        # The operator HOME below which the bootstrap probe creates its short private root.
        self.home = self.root / "home"
        self.home.mkdir()
        # Unit isolation: the version-only fake binaries cannot run the installed fixture turn.
        self.probe: Callable[..., object] | None = lambda **_owners: RecordingProbe()
        self.events: list[str] = []
        self.at_cleanup: dict[str, bool] = {}
        self.after: Callable[[str], None] | None = None

    def run_child(self, receipt: dict, name: str, argv: list[str], env: dict[str, str], **options) -> bytes:
        """The installer's children; ``prove`` routes their launches, like every other child's, through the tree.

        The ``after`` hook mutates the run's files, so it never runs while the tree holds an unresolved child.
        """
        try:
            return command(receipt, name, argv, env, **options)
        finally:
            if self.after is not None and self.tree.unresolved is None:
                self.after(name)

    def spy(self, owner, name: str, event: str):
        real = getattr(owner, name)

        def recorded(*args, **kwargs):
            self.events.append(event)
            return real(*args, **kwargs)
        return mock.patch.object(owner, name, side_effect=recorded)

    def prove(self, *, bootstrap_parent: Path | None = None) -> int:
        self.printed = io.StringIO()
        real_prepare = cleanup.prepare_directory_cleanup

        def prepare(*args, **kwargs):
            self.events.append("cleanup")
            self.at_cleanup.update({name: (self.output / name).exists()
                                    for name in (app.WORKSPACE_NAME,)})
            return real_prepare(*args, **kwargs)

        environment = {"PATH": os.pathsep.join([str(self.root / "bin"), os.environ["PATH"]]),
                       "FIXTURE_LOG": str(self.log_path), "FIXTURE_ROUTES": str(self.routes_path),
                       "GH_TOKEN": "private-canary", "HOME": str(self.home)}
        request = proof_input.ProofRequest(artifact_id=ARTIFACT_ID, channel=InstallChannel.SHELL, output_dir=self.output,
                                   checkout=self.repository.path, bootstrap_parent=bootstrap_parent)
        ports = ConsumerPorts(run=self.run_child, which=shutil.which)
        probe = (contextlib.nullcontext() if self.probe is None
                 else mock.patch.object(app, "InstalledBootstrapProbe", self.probe))
        # The fake artifact package and version-only Delegate isolate the existing
        # artifact/install/lifecycle composition. Packed setup has its own real-child cases.
        skill_manifest = mock.Mock()
        skill_manifest.digests.return_value = {}
        with mock.patch.object(app, "fetch_skill_manifest", return_value=skill_manifest), \
                mock.patch.object(installer, "_require_package_identity",
                                  side_effect=lambda request: sha(request.files.package.read_bytes())), \
                mock.patch.object(CandidateSetup, "fresh") as fresh, \
                mock.patch.object(CandidateSetup, "verify_repeat", return_value={"repeat": "completed"}) as repeat, \
                mock.patch.dict(os.environ, environment), observed_children(self.tree), probe, \
                self.spy(app, "export_file", "export"), \
                mock.patch.object(cleanup, "prepare_directory_cleanup", side_effect=prepare), \
                contextlib.redirect_stderr(self.printed):
            result = app.prove_candidate_install(request, ports=ports)
            self.setup_calls = (fresh.call_count, repeat.call_count)
            return result

    def receipt(self) -> dict:
        return json.loads((self.output / app.RECEIPT_NAME).read_text(encoding="utf-8"))

    def test_a_verified_install_records_actual_facts_and_cleans_the_workspace(self) -> None:
        self.assertEqual(self.prove(), 0)
        self.assertEqual(self.setup_calls, (1, 1))
        self.assertEqual(self.events, ["export", "cleanup"])
        self.assertEqual(self.at_cleanup, {app.WORKSPACE_NAME: True})
        self.assertFalse((self.output / app.WORKSPACE_NAME).exists())
        receipt = self.receipt()
        self.assertEqual((receipt["verdict"], receipt["cleanup"]["status"]), ("pass", "complete"))
        facts = receipt["candidate_install"]
        self.assertEqual((facts["status"], facts["artifact_id"]), ("verified", ARTIFACT_ID))
        self.assertEqual(facts["installation"]["tag"], self.manifest.build_tag)
        self.assertEqual(self.requested(), [*ENDPOINTS.values(), DOWNLOAD])
        self.assertNotIn("private-canary", json.dumps(receipt))
        self.assertNotIn("CPU admission disabled by caller; host load source and installer-descendant closure are unproven.",
                         receipt["unresolved_limits"])

    def test_the_real_probe_refuses_the_version_only_install_and_retains_its_root(self) -> None:
        self.probe = None
        self.assertEqual(self.prove(), 1)
        self.assertRetained("candidate_bootstrap_unresolved")
        receipt = self.receipt()
        # The job log alone names the failure, its owner and the step that was running.
        self.assertIn(f"candidate_bootstrap_unresolved ({receipt['failure']['stage']}) during "
                      "candidate-install-shell\n", self.printed.getvalue())
        bootstrap = receipt["candidate_install"]["bootstrap"]
        root = Path(bootstrap["root"])
        self.assertEqual(root.parent, self.home.resolve())
        self.assertIn(str(root), receipt["cleanup"]["retained_paths"])
        self.assertEqual((bootstrap["status"], bootstrap["failure"]["type"]), ("failed", "RuntimeError"))
        self.assertEqual(len(bootstrap["unresolved_ownership"]), 1)
        self.assertNotIn("private-canary", json.dumps(receipt))
        # The test's own proof before the tree removes the root: the stand-in exited 8 and left no state.
        dispatch = json.loads((root / "r" / "packaged-dispatch.json").read_text(encoding="utf-8"))
        self.assertEqual(dispatch["exit_code"], 8)
        self.assertEqual(list((root / "h").iterdir()), [])

    def test_a_selected_parent_holds_the_real_probe_root_and_the_operator_home_stays_untouched(self) -> None:
        selected = self.root / "s"
        selected.mkdir()
        self.probe = None
        self.assertEqual(self.prove(bootstrap_parent=selected), 1)
        self.assertRetained("candidate_bootstrap_unresolved")
        receipt = self.receipt()
        root = Path(receipt["candidate_install"]["bootstrap"]["root"])
        self.assertEqual((root.parent, receipt["candidate_install"]["bootstrap_parent"]),
                         (selected.resolve(), str(selected.resolve())))
        self.assertIn(str(root), receipt["cleanup"]["retained_paths"])
        self.assertEqual(list(self.home.iterdir()), [])

    def assertRetained(self, code: str) -> None:
        receipt = self.receipt()
        workspace = self.output / app.WORKSPACE_NAME
        self.assertEqual((receipt["verdict"], receipt["failure"]["code"]), ("fail", code))
        self.assertEqual(receipt["cleanup"]["status"], "retained-for-investigation")
        self.assertTrue(workspace.is_dir())
        self.assertIn(str(workspace.resolve()), receipt["cleanup"]["retained_paths"])
        self.assertNotIn("cleanup", self.events)
        self.assertNotEqual(receipt["candidate_install"]["status"], "verified")

    def assertUnprovenChildRetained(self, fault: ChildFault, stage: str) -> None:
        """One faulted child: the tree saw the original, the gate retained, then the test's proof removes."""
        with mock.patch.object(commands, "run_bounded_command", fault), \
                mock.patch.object(github, "run_bounded_command", fault):
            code = self.prove()
        self.assertIs(type(self.tree.unresolved), BoundedCommandError)
        assert isinstance(self.tree.unresolved, BoundedCommandError)
        self.assertIs(self.tree.unresolved.reason, CommandFailure.TIMEOUT)
        self.assertEqual(code, 1)
        self.assertRetained("command_timeout")
        self.assertEqual(self.receipt()["failure"]["stage"], stage)
        settle_retained(self, self.tree, fault, (self.output / app.WORKSPACE_NAME, self.output / app.RECEIPT_NAME))

    def test_an_unproven_default_path_child_retains_the_workspace_and_the_tree(self) -> None:
        fault = ChildFault(lambda argv: argv[:1] == ["delegate"])
        self.assertUnprovenChildRetained(fault, "delegate-version")
        self.assertGreater(fault.launched, 0)

    def test_an_unproven_github_child_retains_the_workspace_and_the_tree(self) -> None:
        self.assertUnprovenChildRetained(ChildFault(lambda argv: argv[:1] == ["gh"]), "github-api")

    def test_a_mutation_hook_never_runs_after_an_unproven_installer_child(self) -> None:
        hooks: list[str] = []
        later = self.repository.path / "later.txt"

        def mutate(name: str) -> None:
            hooks.append(name)
            later.write_bytes(b"later\n")
        self.after = mutate
        shell = shutil.which("sh")
        fault = ChildFault(lambda argv: argv[:1] == [shell])
        with mock.patch.object(commands, "run_bounded_command", fault), \
                mock.patch.object(github, "run_bounded_command", fault):
            code = self.prove()
        receipt, mutated = self.receipt(), later.exists()
        settle_retained(self, self.tree, fault, (self.output / app.WORKSPACE_NAME, self.output / app.RECEIPT_NAME))
        self.assertEqual((hooks, mutated), ([], False))
        self.assertIs(type(self.tree.unresolved), BoundedCommandError)
        assert isinstance(self.tree.unresolved, BoundedCommandError)
        self.assertIs(self.tree.unresolved.reason, CommandFailure.TIMEOUT)
        self.assertEqual(code, 1)
        self.assertEqual((receipt["failure"]["code"], receipt["failure"]["stage"]),
                         ("command_timeout", "candidate-shell-install"))


if __name__ == "__main__":
    unittest.main()
