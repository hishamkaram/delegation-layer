"""Retain resources across unproven upload closure."""

from __future__ import annotations

from pathlib import Path
import sys
import unittest
from unittest.mock import patch

if __package__ in (None, ""):
    sys.path.insert(0, str(Path(__file__).resolve().parents[4]))

from scripts.release_tests.publication.github import fixture as support
from scripts.acceptance.processes.control.contracts import BoundedCommandError
from scripts.acceptance.processes.control.contracts import CommandFailure
from scripts.release_verification import tag as release_tag
from scripts.acceptance.evidence.source import VerificationError
from scripts.release_tests.publication.github.fixture import MERGED, TAG, DeliveryCase
from scripts.release_tests.publication.github.requests import CREATE, GENERATE, CREATE_REF


class UnprovenClosureRetentionTests(DeliveryCase):
    """Command-owner failures outside the observed client still retain the containing tree."""

    def test_unproven_upload_closure_retains_the_tree_and_stops(self):
        injected = VerificationError("command_timeout", "candidate-release-upload")

        def fail(count: int) -> None:
            raise injected

        raised = self.refused("command_timeout", self.prepare, before_upload=fail)
        self.assertEqual(len(self.uploads), 1)
        self.assert_retained(raised, injected, [GENERATE, CREATE])

    def test_unproven_tag_resolution_in_preparation_retains_the_tree(self):
        self.edit(lambda state: state["refs"].update({f"refs/tags/{TAG}": {"type": "commit", "sha": MERGED}}))
        injected = VerificationError("command_timeout", "github-release-ref")
        with patch.object(release_tag, "command", side_effect=injected) as resolver:
            raised = self.refused("command_timeout", self.prepare)
        self.assertEqual(resolver.call_count, 1)
        self.assert_retained(raised, injected, [])

    def test_an_original_unconverted_upload_failure_reaches_the_tree_through_the_port(self):
        injected = BoundedCommandError(CommandFailure.TIMEOUT)
        real = support.command

        def upload_fault(receipt, name, argv, env, **options):
            if name == "candidate-release-upload":
                raise injected
            return real(receipt, name, argv, env, **options)

        with patch.object(support, "command", upload_fault), self.assertRaises(BoundedCommandError) as caught:
            self.prepare()
        self.assertEqual(len(self.uploads), 1)
        self.assert_retained(caught.exception, injected, [GENERATE, CREATE])

    def test_unproven_tag_resolution_after_ref_creation_retains_the_tree(self):
        prepared = self.prepare()
        writes = self.mutations()
        injected = VerificationError("command_timeout", "github-release-ref")
        with patch.object(release_tag, "command", side_effect=injected) as resolver:
            raised = self.refused("command_timeout", self.publish, prepared)
        self.assertEqual(resolver.call_count, 1)
        self.assert_retained(raised, injected, [*writes, CREATE_REF])


if __name__ == "__main__":
    unittest.main()
