"""Output isolation and explicit bootstrap parent selection."""

from __future__ import annotations

import contextlib
import io
import os
from pathlib import Path
import sys
import unittest
from unittest import mock

repository_root = str(Path(__file__).resolve().parents[3])
if repository_root not in sys.path:
    sys.path.insert(0, repository_root)

from scripts.release_verification.candidate_install import cli
from scripts.release_verification.candidate_install import proof as app
from scripts.release_verification.candidate_install import admission as proof_input
from scripts.release_tests.candidate.identity import ARTIFACT_ID
from scripts.release_tests.candidate_install.checkout import ProofCase


class OutputDirectoryTests(ProofCase):
    def test_unownable_output_directories_refuse_before_anything_is_created(self) -> None:
        existing = self.tree.root / "existing"
        existing.mkdir()
        cases = {
            "candidate_install_output_invalid": self.request(output=Path("relative")),
            "candidate_install_output_exists": self.request(output=existing),
            "candidate_install_output_overlap": self.request(output=self.checkout / "output"),
        }
        for code, request in cases.items():
            with self.subTest(code=code):
                self.assertRefused(code, app.prove_candidate_install, request)
        self.assertFalse((self.checkout / "output").exists())
        self.assertEqual(list(existing.iterdir()), [])


class BootstrapParentTests(ProofCase):
    """Explicit bootstrap inputs reach the application boundary; omitted inputs retain their defaults."""

    def setUp(self) -> None:
        super().setUp()
        self.home = self.tree.root / "home"
        self.home.mkdir()
        environment = mock.patch.dict(os.environ, {"HOME": str(self.home)})
        environment.start()
        self.addCleanup(environment.stop)

    def parse(self, *extra: str) -> proof_input.ProofRequest:
        """The request the real contributor CLI builds, captured before any proof step runs."""
        requests: list[proof_input.ProofRequest] = []
        with mock.patch.object(cli, "prove_candidate_install", lambda request: requests.append(request) or 0):
            self.assertEqual(cli.main(["--artifact-id", str(ARTIFACT_ID), "--channel", "shell",
                                       "--output-dir", str(self.tree.root / "output"), *extra]), 0)
        (request,) = requests
        return request

    def test_the_cli_passes_only_an_explicit_parent_and_the_default_resolves_home(self) -> None:
        self.assertIsNone(self.parse().bootstrap_parent)
        self.assertEqual(proof_input.require_bootstrap_parent(self.request()), self.home.resolve())
        short = self.tree.root / "short"
        short.mkdir()
        (self.tree.root / "link").symlink_to(short)
        request = self.parse("--bootstrap-parent", str(self.tree.root / "link"))
        self.assertEqual(request.bootstrap_parent, self.tree.root / "link")
        self.assertEqual(proof_input.require_bootstrap_parent(request), short.resolve())

    def test_cpu_guard_is_default_on_and_only_explicit_false_disables_it(self) -> None:
        self.assertIs(self.parse("--bootstrap-cpu-guard", "false").bootstrap_cpu_guard, False)
        self.assertIs(self.parse().bootstrap_cpu_guard, True)
        self.assertIs(self.parse("--bootstrap-cpu-guard", "true").bootstrap_cpu_guard, True)

    def test_invalid_cpu_guard_is_rejected_before_the_proof_runs(self) -> None:
        with mock.patch.object(cli, "prove_candidate_install") as prove, contextlib.redirect_stderr(io.StringIO()):
            with self.assertRaises(SystemExit) as caught:
                cli.main(["--artifact-id", str(ARTIFACT_ID), "--channel", "shell",
                          "--output-dir", str(self.tree.root / "output"), "--bootstrap-cpu-guard", "0"])
        self.assertEqual(caught.exception.code, 2)
        prove.assert_not_called()
        self.assertFalse((self.tree.root / "output").exists())

    def test_an_invalid_parent_refuses_before_the_output_or_the_probe_exists(self) -> None:
        a_file = self.tree.root / "a-file"
        a_file.write_text("not a directory\n")
        cases = {"relative": Path("short"), "dotdot": self.home / ".." / "home",
                 "missing": self.tree.root / "missing", "file": a_file}
        probe = mock.Mock()
        with mock.patch.object(app, "InstalledBootstrapProbe", probe):
            for name, parent in cases.items():
                with self.subTest(case=name):
                    request = self.parse("--bootstrap-parent", str(parent))
                    self.assertRefused("candidate_install_bootstrap_parent_invalid",
                                       app.prove_candidate_install, request)
                    self.assertFalse(request.output_dir.exists())
        probe.assert_not_called()


if __name__ == "__main__":
    unittest.main()
