"""Published package and skill input contracts."""

import hashlib
import json
from pathlib import Path
import sys
import unittest

if __package__ in (None, ""):
    sys.path.insert(0, str(Path(__file__).resolve().parents[3]))

from scripts.acceptance.evidence import source as commands
from scripts.release_verification.published import registry, latest as latest_rule, skill, environment as environment_rules
from scripts.acceptance.evidence.source import VerificationError
from scripts.release_tests.published.fixture import TAG, RELEASE_COMMIT, integrity


class PublishedRulesTests(unittest.TestCase):
    def test_repository_skill_files_fit_published_source_capture_bound(self):
        skill_root = Path(__file__).resolve().parents[3] / "skills" / "agent-integration"
        files = sorted(path for path in skill_root.rglob("*") if path.is_file())
        self.assertTrue(files, "published skill source is missing")
        for path in files:
            with self.subTest(path=path.relative_to(skill_root).as_posix()):
                self.assertLessEqual(path.stat().st_size, commands.MAX_OUTPUT,
                                     "published source capture cannot retrieve this skill file")

    def test_decide_latest_requires_both_channels_to_equal_target(self):
        self.assertTrue(latest_rule.decide_latest("1.2.3", "v1.2.3", TAG).run_default)
        self.assertFalse(latest_rule.decide_latest("1.2.3", "v1.2.4", TAG).run_default)
        self.assertFalse(latest_rule.decide_latest("1.2.4", "v1.2.3", TAG).run_default)

    def test_tree_listing_rejects_truncation_links_duplicates_and_missing_skill(self):
        sha = "1" * 40
        head = "truncated\tfalse\n"
        def row(path, kind="blob", mode="100644"):
            return f"skills/agent-integration/{path}\t{kind}\t{mode}\t{sha}\t1\n"
        cases = {
            "truncated": "truncated\ttrue\n" + row("SKILL.md"),
            "symlink": head + row("SKILL.md") + row("link", mode="120000"),
            "submodule": head + row("SKILL.md") + row("sub", kind="commit", mode="160000"),
            "duplicate": head + row("SKILL.md") + row("SKILL.md"),
            "traversal": head + row("SKILL.md") + row("../x"),
            "no-skill": head + row("other.md"),
            "empty": head,
        }
        for label, listing in cases.items():
            with self.subTest(label), self.assertRaises(VerificationError):
                skill.parse_tree_listing(listing.encode())
        self.assertEqual(len(skill.parse_tree_listing((head + row("SKILL.md") + row("a/b.md")).encode())), 2)

    def test_npm_view_accepts_nested_dist_form(self):
        data = b"package"
        document = {"name": "delegation-layer", "version": "1.2.3", "dist": {
            "integrity": integrity(data), "shasum": hashlib.sha1(data).hexdigest(),
            "tarball": registry.registry_tarball_url("1.2.3")}}
        identity = registry.parse_npm_view(json.dumps(document).encode(), "1.2.3", RELEASE_COMMIT)
        self.assertEqual(identity.integrity, integrity(data))

    def test_npm_output_shapes_from_every_supported_npm_are_accepted(self):
        data = b"package"
        flat = {"name": "delegation-layer", "version": "1.2.3", "dist.integrity": integrity(data),
                "dist.shasum": hashlib.sha1(data).hexdigest(),
                "dist.tarball": registry.registry_tarball_url("1.2.3")}
        for document in (flat, [flat]):
            identity = registry.parse_npm_view(json.dumps(document).encode(), "1.2.3", RELEASE_COMMIT)
            entry = {"name": "delegation-layer", "version": "1.2.3", "filename": "d-1.2.3.tgz",
                     "integrity": identity.integrity, "shasum": identity.shasum}
            for packed in ([entry], {"delegation-layer": entry}):
                self.assertEqual(registry.parse_pack_filename(json.dumps(packed).encode(), identity), "d-1.2.3.tgz")
        with self.assertRaises(VerificationError):
            registry.parse_npm_view(json.dumps([flat, flat]).encode(), "1.2.3", RELEASE_COMMIT)
        self.assertEqual(registry.parse_npm_latest(b'"1.2.3"'), "1.2.3")
        self.assertEqual(registry.parse_npm_latest(b'["1.2.3"]'), "1.2.3")
        with self.assertRaises(VerificationError):
            registry.parse_npm_latest(b'["1.2.3", "1.2.4"]')

    def test_environment_allowlist_drops_every_credential(self):
        inherited = {"NPM_TOKEN": "x", "NODE_AUTH_TOKEN": "x", "GH_TOKEN": "x", "SSL_CERT_DIR": "/certs",
                     "HOMEBREW_GITHUB_API_TOKEN": "x"}
        for env in (
                environment_rules.npm_environment(
                    path="/p", home="/h", cache="/c", user_npmrc="/u", global_npmrc="/g", inherited=inherited),
                environment_rules.homebrew_environment(path="/p", home="/h", inherited=inherited)):
            self.assertEqual(env["PATH"], "/p")
            self.assertEqual(env["SSL_CERT_DIR"], "/certs")
            self.assertFalse({"NPM_TOKEN", "NODE_AUTH_TOKEN", "GH_TOKEN", "HOMEBREW_GITHUB_API_TOKEN"} & set(env))


if __name__ == "__main__":
    unittest.main()
