"""Proof gate cleanup, retention and onboarding wiring."""

from __future__ import annotations

from dataclasses import replace
from pathlib import Path
import sys
import unittest
from unittest import mock

repository_root = str(Path(__file__).resolve().parents[3])
if repository_root not in sys.path:
    sys.path.insert(0, repository_root)

from scripts.acceptance.processes.control.contracts import BoundedCommandError
from scripts.acceptance.processes.control.contracts import CommandFailure
from scripts.release_verification.candidate_install import proof as app
from scripts.acceptance.evidence import source as commands
from scripts.release_verification.transport import github
from scripts.release_verification.candidate_install.channels import InstallChannel
from scripts.release_tests.fault import ChildFault, settle_retained
from scripts.release_tests.candidate_install.checkout import ProofCase


class GateTests(ProofCase):
    def test_an_unproven_github_child_retains_the_workspace_and_reports_it(self) -> None:
        output = self.tree.root / "output"
        fault = ChildFault(lambda argv: argv[:1] == ["gh"])
        with mock.patch.object(commands, "run_bounded_command", fault), \
                mock.patch.object(github, "run_bounded_command", fault):
            code = self.call(app.prove_candidate_install, self.request())
        # The tree observed the original fault before the gate converted it into the receipt.
        self.assertIs(type(self.tree.unresolved), BoundedCommandError)
        assert isinstance(self.tree.unresolved, BoundedCommandError)
        self.assertIs(self.tree.unresolved.reason, CommandFailure.TIMEOUT)
        self.assertEqual(code, 1)
        receipt = self.receipt(output)
        failure = receipt["failure"]
        self.assertEqual((failure["code"], failure["stage"]), ("command_timeout", "github-api"))
        workspace = output / app.WORKSPACE_NAME
        self.assertEqual(receipt["candidate_install"]["unresolved_ownership"]["workspace"], str(workspace))
        self.assertIn(str(workspace.resolve()), receipt["cleanup"]["retained_paths"])
        settle_retained(self, self.tree, fault, (workspace, output / app.RECEIPT_NAME))


class OnboardingWiringTests(ProofCase):
    def test_production_proof_always_requests_packed_onboarding_for_every_channel(self) -> None:
        artifact = mock.Mock()
        artifact.manifest = self.manifest
        artifact.locator.repository = "hishamkaram/delegation-layer"
        artifact.observation_record.return_value = {"verified": True}
        skill = mock.Mock()
        skill.digests.return_value = {}
        for channel in InstallChannel:
            with self.subTest(channel=channel):
                output = self.tree.root / channel.value
                request = replace(self.request(output=output, channel=channel), bootstrap_parent=self.tree.root,
                                  bootstrap_cpu_guard=False)
                facts = mock.Mock()
                facts.installs = (mock.Mock(channel=channel.value),)
                facts.to_record.return_value = {"channel": channel.value}
                with mock.patch.object(app, "load_candidate_artifact", return_value=artifact), \
                        mock.patch.object(app, "extract_archive"), mock.patch.object(app, "inspect_binaries"), \
                        mock.patch.object(app, "fetch_skill_manifest", return_value=skill), \
                        mock.patch.object(app, "InstalledBootstrapProbe", wraps=app.InstalledBootstrapProbe) as probe, \
                        mock.patch.object(app, "verify_candidate_install", return_value=facts) as verify:
                    self.assertEqual(self.call(app.prove_candidate_install, request), 0)
                probe.assert_called_once()
                self.assertIs(probe.call_args.kwargs["cpu_guard"], False)
                ((install_request,), options) = verify.call_args
                self.assertIs(options["onboarding"], True)
                self.assertEqual(options["channels"], (channel.value,))
                self.assertIsNotNone(install_request.files.package)
                receipt = self.receipt(output)
                self.assertEqual(receipt["verdict"], "pass")
                self.assertEqual(receipt["unresolved_limits"].count(
                    "CPU admission disabled by caller; host load source and installer-descendant closure are unproven."), 1)


if __name__ == "__main__":
    unittest.main()
