"""Guard latest-version progression."""

from __future__ import annotations

from pathlib import Path
import sys
import unittest

if __package__ in (None, ""):
    sys.path.insert(0, str(Path(__file__).resolve().parents[4]))

from scripts.release_verification.publication.contract import Absent
from scripts.release_verification.publication.latest import require_latest_delivery
from scripts.release_tests.publication.policy.fixture import VERSION, ContractCase


class LatestDeliveryTests(ContractCase):
    def require(self, version, latest, resume_published=False):
        require_latest_delivery(version=version, latest_version=latest, resume_published=resume_published)

    def test_strictly_newer_version_is_ordered_numerically(self):
        for version, latest in (("0.10.0", "0.9.0"), ("0.1.10", "0.1.9"), ("1.0.0", "0.99.99"),
                                (VERSION, "0.1.36")):
            with self.subTest(version=version, latest=latest):
                self.require(version, latest)

    def test_first_release_has_no_latest(self):
        self.require(VERSION, Absent.ABSENT)

    def test_equal_version_is_permitted_only_on_published_resume(self):
        self.require(VERSION, VERSION, resume_published=True)
        self.assertCode("candidate_version_not_newer", self.require, VERSION, VERSION)

    def test_older_version_is_always_refused(self):
        self.assertCode("candidate_version_not_newer", self.require, "0.9.0", "0.10.0")
        self.assertCode("candidate_version_resume_not_latest", self.require, "0.9.0", "0.10.0", True)

    def test_resume_requires_this_version_to_be_the_latest(self):
        for latest in (Absent.ABSENT, "0.1.36"):
            with self.subTest(latest=latest):
                self.assertCode("candidate_version_resume_not_latest", self.require, VERSION, latest, True)

    def test_malformed_versions_and_flags_are_refused(self):
        for value in ("0.1", "v0.1.37", "01.1.1", "1.0.0-rc.1", "1.0.0 ", "", None, True, 1):
            with self.subTest(value=value):
                self.assertCode("candidate_field_invalid", self.require, value, "0.1.36")
                self.assertCode("candidate_field_invalid", self.require, VERSION, value)
        for flag in (1, None, "true"):
            with self.subTest(flag=flag):
                self.assertCode("candidate_field_invalid", self.require, VERSION, "0.1.36", flag)


if __name__ == "__main__":
    unittest.main()
