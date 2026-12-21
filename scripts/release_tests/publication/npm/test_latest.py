"""Guard npm latest progression."""

from __future__ import annotations

from pathlib import Path
import sys
import unittest

if __package__ in (None, ""):
    sys.path.insert(0, str(Path(__file__).resolve().parents[4]))

from scripts.acceptance.processes.control.contracts import BoundedCommandError
from scripts.acceptance.processes.control.contracts import CommandFailure
from scripts.release_tests.candidate.identity import VERSION
from scripts.release_tests.publication.npm.fixture import VERSIONS, Fault, NpmDeliveryCase, METADATA, LATEST, PUBLISH


class LatestGuardTests(NpmDeliveryCase):
    """Before publishing, npm's own ``latest`` must be strictly older than the target."""

    def test_newer_or_equal_npm_latest_refuses_without_publishing(self):
        for latest in ("0.1.40", VERSION):
            with self.subTest(latest=latest):
                self.reset()
                self.edit(lambda state, latest=latest: state.update(latest=latest))
                self.refused("candidate_version_not_newer")
                self.assertEqual(self.calls, [VERSIONS, LATEST])
                self.assertEqual((self.keys(), self.sleeps), (["versions", "latest"], []))
                self.assertEqual(self.state()["latest"], latest)

    def test_older_npm_latest_is_read_once_before_the_one_publish(self):
        self.deliver()
        self.assertEqual(self.calls[:3], [VERSIONS, LATEST, PUBLISH])
        self.assertEqual((self.calls.count(LATEST), self.calls.count(PUBLISH)), (1, 1))

    def test_failed_or_malformed_latest_read_stops_with_its_original_error(self):
        for fault, code in ((Fault("latest", output='{"error":{"code":"E404"}}'), "command_failed"),
                            (Fault("latest", output='"next"', exit=0), "npm_latest_invalid"),
                            (Fault("latest", output="[]", exit=0), "npm_latest_invalid")):
            with self.subTest(code=code, output=fault.output):
                self.reset()
                self.fault(fault)
                self.refused(code)
                self.assertEqual(self.calls, [VERSIONS, LATEST])
                self.assertEqual(self.keys(), ["versions", "latest"])

    def test_unknown_latest_read_stops_and_retains_the_tree(self):
        injected = BoundedCommandError(CommandFailure.TIMEOUT)
        with self.assertRaises(BoundedCommandError) as caught:
            self.deliver(inject={LATEST: injected})
        self.assertEqual(self.calls, [VERSIONS, LATEST])
        self.assertEqual(self.keys(), ["versions"])
        self.assert_retained(caught.exception, injected)

    def test_existing_exact_package_at_latest_skips_without_publish_or_retag(self):
        self.publish_existing(self.data)
        self.deliver()
        self.assertEqual(self.calls, [VERSIONS, METADATA, LATEST])
        self.assertFalse(any(word in entry["argv"] for entry in self.log() for word in ("publish", "dist-tag")))


if __name__ == "__main__":
    unittest.main()
