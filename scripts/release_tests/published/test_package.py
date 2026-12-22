"""Npm archive identity screening is independent of the host filesystem."""

import unittest

from scripts.acceptance.evidence.source import VerificationError
from scripts.release_tests.published.fixture import SKILL_SOURCE, package_tarball
from scripts.release_verification.published.package import read_package


class PackageDestinationTests(unittest.TestCase):
    def test_conflicts_with_protected_paths_fail_in_both_archive_orders(self):
        skill = {**SKILL_SOURCE, "references/café.md": b"canonical"}
        for alias in (
            "package/PACKAGE.JSON",
            "another/Package.json",
            "package/Release/checksums.txt",
            "package/release//checksums.txt",
            "package/scripts/Installer/cli/launch.mjs",
            "package/SKILLS/agent-integration/SKILL.md",
            "package/skills/Agent-Integration/SKILL.md",
            "package/skills/agent-integration/skill.md",
            "package/skills/agent-integration/references/cafe\u0301.md",
            "package/skills/agent-integration/references/A.md",
            "package/skills/agent-integration/REFERENCES/other.md",
            "package/skills/agent-integration/references",
            "package/skills/agent-integration/SKILL.md/child",
        ):
            for order in ("before", "after"):
                with self.subTest(alias=alias, order=order):
                    extra = ((alias, b"conflicting file"),)
                    archive = package_tarball(skill, before=extra) if order == "before" else package_tarball(skill, after=extra)
                    with self.assertRaises(VerificationError) as caught:
                        read_package(archive)
                    self.assertEqual(caught.exception.code, "npm_pack_member_invalid")

    def test_packaged_release_is_unique_and_byte_exact(self):
        checksums = b"archive checksums\n"
        entry = ("package/release/checksums.txt", checksums)
        self.assertEqual(read_package(package_tarball(SKILL_SOURCE, after=(entry,))).checksums, checksums)
        with self.assertRaises(VerificationError) as caught:
            read_package(package_tarball(SKILL_SOURCE, before=(entry,), after=(entry,)))
        self.assertEqual(caught.exception.code, "npm_pack_member_invalid")

    def test_unrelated_packaged_names_do_not_change_the_verified_files(self):
        expected = read_package(package_tarball(SKILL_SOURCE))
        extras = (("package/docs/Guide.md", b"guide"), ("package/docs/guide.md", b"other"))
        self.assertEqual(read_package(package_tarball(SKILL_SOURCE, after=extras)), expected)

    def test_skill_can_contain_an_independent_package_manifest(self):
        skill = {**SKILL_SOURCE, "package.json": b'{"name":"embedded"}'}
        contents = read_package(package_tarball(skill))
        self.assertEqual(contents.manifest["name"], "delegation-layer")
        self.assertEqual(set(contents.skill_digests), set(skill))
