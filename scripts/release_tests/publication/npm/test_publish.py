"""Publish a candidate TGZ once."""

from __future__ import annotations

from pathlib import Path
import sys
import unittest

if __package__ in (None, ""):
    sys.path.insert(0, str(Path(__file__).resolve().parents[4]))

from scripts.acceptance.evidence.digests import sha
from scripts.acceptance.evidence.source import VerificationError
from scripts.release_verification.published.registry import NPM_REGISTRY
from scripts.release_verification.published.registry import npm_integrity
from scripts.release_verification.published.registry import npm_shasum
from scripts.release_tests.candidate.identity import VERSION
from scripts.release_tests.publication.npm.fixture import TGZ, VERSIONS, CONFIRM_ROUND, Fault, NpmDeliveryCase, LATEST, PUBLISH


class PublishTests(NpmDeliveryCase):
    def test_absent_version_publishes_the_exact_tgz_once_then_confirms_identity_and_latest(self):
        identity = self.deliver()
        self.assertEqual(self.keys(), ["versions", "latest", "publish", "versions", "metadata", "latest"])
        self.assertEqual(self.calls, [VERSIONS, LATEST, PUBLISH, *CONFIRM_ROUND])
        self.assertEqual(self.sleeps, [])
        (publish,) = (entry for entry in self.log() if entry["key"] == "publish")
        self.assertEqual(publish["argv"], ["publish", str(self.payload / TGZ), "--access", "public",
                                           "--ignore-scripts", "--tag", "latest", "--registry", NPM_REGISTRY])
        self.assertEqual(publish["published_sha256"], sha(self.data))
        self.assertEqual((identity.version, identity.integrity, identity.shasum),
                         (VERSION, npm_integrity(self.data), npm_shasum(self.data)))
        self.assertIsNone(identity.git_head)
        self.assertTrue(all(entry["cwd"] == str(self.payload) for entry in self.log()))
        self.assertFalse(any(word in entry["argv"] for entry in self.log()
                             for word in ("pack", "--provenance", "dist-tag", "exec", "install")))
        self.assertEqual((self.payload / TGZ).read_bytes(), self.data)
        self.assert_no_secret_recorded()

    def test_publish_needs_no_credential_variable_and_passes_the_environment_unchanged(self):
        for label, dropped in (("userconfig only", ()), ("neither", ("NPM_CONFIG_USERCONFIG",))):
            with self.subTest(environment=label):
                self.reset()
                environment = {key: value for key, value in self.environment.items() if key not in dropped}
                supplied = dict(environment)
                self.assertNotIn("NODE_AUTH_TOKEN", supplied)
                self.deliver(environment=supplied)
                self.assertEqual(supplied, environment)
                self.assertEqual(self.keys().count("publish"), 1)
                self.assert_environment_unchanged(environment)
                self.assert_no_secret_recorded()

    def test_failed_publish_stops_without_retry_or_observation(self):
        for apply in (False, True):
            with self.subTest(applied=apply):
                self.reset()
                self.fault(Fault("publish", apply=apply))
                self.refused("command_failed")
                self.assertEqual(self.keys(), ["versions", "latest", "publish"])
                self.assertEqual(self.calls, [VERSIONS, LATEST, PUBLISH])
                self.assertEqual((self.receipt["commands"][-1]["exit_code"], self.sleeps), (1, []))

    def test_unknown_publish_outcome_stops_and_retains_the_tree(self):
        injected = VerificationError("command_timeout", PUBLISH)
        with self.assertRaises(VerificationError) as caught:
            self.deliver(inject={PUBLISH: injected})
        self.assertEqual(self.calls, [VERSIONS, LATEST, PUBLISH])
        self.assertEqual((self.keys(), self.sleeps), (["versions", "latest"], []))
        self.assert_retained(caught.exception, injected)


if __name__ == "__main__":
    unittest.main()
