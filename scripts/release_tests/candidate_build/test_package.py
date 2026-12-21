"""Package identity and pack output rules."""

from pathlib import Path
import json
import sys
import unittest

if __package__ in (None, ""):
    sys.path.insert(0, str(Path(__file__).resolve().parents[3]))

from scripts.release_verification.candidate_build import plan, package
from scripts.acceptance.evidence.source import VerificationError
from scripts.release_tests.candidate_build.examples import COMMIT, BASE, REQUEST, refused


class PackageTests(unittest.TestCase):
    def test_package_version_must_match_the_request(self):
        package.require_package_version(b'{"name": "delegation-layer", "version": "0.1.37"}', REQUEST)
        refused(self, "package_version_mismatch", package.require_package_version,
                b'{"name": "delegation-layer", "version": "0.1.36"}', REQUEST)
        refused(self, "package_name_mismatch", package.require_package_version,
                b'{"name": "other", "version": "0.1.37"}', REQUEST)
        refused(self, "package_json_invalid", package.require_package_version, b"not json", REQUEST)
        with self.assertRaises(VerificationError):
            package.require_package_version(b'{"name": "delegation-layer", "version": "0.1.37-rc.1"}', REQUEST)

    def test_request_rejects_unstable_or_malformed_identity(self):
        for changes in ({"version": "0.1.37-rc.1"}, {"version": "v0.1.37"}, {"commit": "abc"},
                        {"base_commit": "G" * 40}, {"repository": "no-slash"}):
            with self.subTest(changes=changes):
                values = {"version": "0.1.37", "commit": COMMIT, "base_commit": BASE,
                          "repository": "hishamkaram/delegation-layer", **changes}
                with self.assertRaises(VerificationError):
                    plan.BuildRequest(**values)
        self.assertEqual(REQUEST.tag, "v0.1.37")

    def test_npm_pack_report_must_name_the_one_expected_tarball(self):
        good = b'[{"id": "delegation-layer@0.1.37", "filename": "delegation-layer-0.1.37.tgz"}]'
        self.assertEqual(package.packed_filename(good, "0.1.37"), "delegation-layer-0.1.37.tgz")
        for report in (b'[{"filename": "other.tgz"}]', b"[]", b'{"filename": "delegation-layer-0.1.37.tgz"}',
                       b'[{"filename": "delegation-layer-0.1.37.tgz"}, {"filename": "x.tgz"}]', b"npm notice"):
            with self.subTest(report=report):
                refused(self, "npm_pack_output_invalid", package.packed_filename, report, "0.1.37")

    def test_npm12_pack_report_keeps_exact_package_identity(self):
        # Captured npm 12.2.2 --json shape; omit unrelated tarball/file metadata.
        report = {"delegation-layer": {
            "id": "delegation-layer@0.5.1", "name": "delegation-layer", "version": "0.5.1",
            "filename": "delegation-layer-0.5.1.tgz",
        }}
        self.assertEqual(package.packed_filename(json.dumps(report).encode(), "0.5.1"),
                         "delegation-layer-0.5.1.tgz")

    def test_npm_pack_report_refuses_ambiguous_or_conflicting_identity(self):
        entry = {"name": "delegation-layer", "version": "0.5.1", "filename": "delegation-layer-0.5.1.tgz"}
        for report in (
            {"other": entry}, {"delegation-layer": entry, "other": entry},
            {"delegation-layer": entry, "error": {}}, {"delegation-layer": [entry]},
            {"delegation-layer": {**entry, "name": "other"}},
            {"delegation-layer": {**entry, "version": "0.5.2"}},
            {"delegation-layer": {**entry, "id": "other@0.5.1"}},
            {"delegation-layer": {**entry, "filename": "delegation-layer-0.5.2.tgz"}},
            {"delegation-layer": {"version": "0.5.1", "filename": entry["filename"]}},
            {"delegation-layer": {"name": "delegation-layer", "filename": entry["filename"]}},
            [{**entry, "name": "other"}], [{**entry, "version": "0.5.2"}],
        ):
            with self.subTest(report=report):
                refused(self, "npm_pack_output_invalid", package.packed_filename,
                        json.dumps(report).encode(), "0.5.1")
        # The established legacy fixture may report only the exact filename.
        self.assertEqual(package.packed_filename(b'[{"filename":"delegation-layer-0.5.1.tgz"}]', "0.5.1"),
                         "delegation-layer-0.5.1.tgz")


if __name__ == "__main__":
    unittest.main()
