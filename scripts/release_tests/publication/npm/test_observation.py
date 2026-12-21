"""Observe the exact registry package identity."""

from __future__ import annotations

from pathlib import Path
import sys
import unittest

if __package__ in (None, ""):
    sys.path.insert(0, str(Path(__file__).resolve().parents[4]))

from scripts.acceptance.processes.control.contracts import BoundedCommandError
from scripts.acceptance.processes.control.contracts import CommandFailure
from scripts.acceptance.evidence.source import MAX_OUTPUT
from scripts.release_verification.published.registry import npm_integrity
from scripts.release_tests.candidate.identity import COMMIT
from scripts.release_tests.publication.npm.fixture import OLDER, OTHER_COMMIT, VERSIONS, Fault, NpmDeliveryCase, METADATA, LATEST


class ObservationTests(NpmDeliveryCase):
    def test_existing_exact_package_skips_with_optional_git_head(self):
        for extra in ({"gitHead": None}, {}, {"gitHead": COMMIT}):
            with self.subTest(git_head=extra):
                self.reset()
                self.publish_existing(self.data, **extra)
                identity = self.deliver()
                self.assertEqual(self.keys(), ["versions", "metadata", "latest"])
                self.assertEqual(self.calls, [VERSIONS, METADATA, LATEST])
                self.assertEqual(self.sleeps, [])
                self.assertEqual(identity.git_head, extra.get("gitHead"))
                self.assert_no_secret_recorded()

    def test_existing_package_with_other_bytes_or_revision_refuses(self):
        cases = ((b"other bytes", {}, "candidate_npm_conflict"),
                 (None, {"gitHead": OTHER_COMMIT}, "npm_package_revision_mismatch"))
        for data, extra, code in cases:
            with self.subTest(code=code):
                self.reset()
                self.publish_existing(self.data if data is None else data, **extra)
                self.refused(code)
                self.assertEqual(self.keys(), ["versions", "metadata"])

    def test_existing_exact_package_with_other_latest_refuses_without_retagging(self):
        self.publish_existing(self.data)
        self.edit(lambda state: state.update(latest=OLDER))
        self.refused("candidate_npm_latest_mismatch")
        self.assertEqual((self.keys(), self.sleeps), (["versions", "metadata", "latest"], []))

    def test_failed_or_malformed_listing_is_never_absence(self):
        cases = (
            (Fault("versions", output='{"error":{"code":"E404"}}'), "command_failed"),
            (Fault("versions", output="not json", exit=0), "candidate_npm_versions_invalid"),
            (Fault("versions", output="{}", exit=0), "candidate_npm_versions_invalid"),
            (Fault("versions", output="[]", exit=0), "candidate_npm_versions_invalid"),
            (Fault("versions", output='"0.1.36"', exit=0), "candidate_npm_versions_invalid"),
            (Fault("versions", output='["0.1.36", 1]', exit=0), "candidate_npm_versions_invalid"),
            (Fault("versions", output='["0.1.36", "0.1.36"]', exit=0), "candidate_npm_versions_invalid"),
            (Fault("versions", output=" " * (MAX_OUTPUT + 1) + "[]", exit=0), "command_output_exceeded"),
        )
        for fault, code in cases:
            with self.subTest(code=code, output=(fault.output or "")[:20]):
                self.reset()
                self.fault(fault)
                self.refused(code)
                self.assertEqual(self.calls, [VERSIONS])
                self.assertEqual(self.keys(), ["versions"])

    def test_listed_version_with_malformed_metadata_refuses(self):
        self.publish_existing(self.data)
        self.fault(Fault("metadata", output='[{"name": "delegation-layer"}, {}]', exit=0))
        self.refused("npm_view_invalid")
        self.assertEqual(self.keys(), ["versions", "metadata"])

    def test_resume_refuses_absent_package_and_accepts_the_exact_one(self):
        self.refused("candidate_resume_mutation_refused", resume_published=True)
        self.assertEqual(self.keys(), ["versions"])
        self.reset()
        self.publish_existing(self.data)
        self.assertEqual(self.deliver(resume_published=True).integrity, npm_integrity(self.data))
        self.assertEqual(self.keys(), ["versions", "metadata", "latest"])
        self.assertEqual(self.sleeps, [])

    def test_original_unproven_listing_failure_reaches_the_tree(self):
        injected = BoundedCommandError(CommandFailure.TIMEOUT)
        with self.assertRaises(BoundedCommandError) as caught:
            self.deliver(inject={VERSIONS: injected})
        self.assertEqual(self.keys(), [])
        self.assert_retained(caught.exception, injected)


if __name__ == "__main__":
    unittest.main()
