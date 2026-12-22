"""Published npm installation and verification through controlled ports."""

import hashlib
import json
from pathlib import Path
import sys
import unittest
from unittest.mock import patch

if __package__ in (None, ""):
    sys.path.insert(0, str(Path(__file__).resolve().parents[3]))

from scripts.release_verification import installation
from scripts.release_verification.published import consumer as published
from scripts.acceptance.evidence.source import VerificationError
from scripts.release_tests.published.fixture import TAG, SECRET, REPO, SKILL_SOURCE, integrity, package_tarball, FakeWorld, PublishedBase


class PublishedNpmTests(PublishedBase):
    def test_explicit_and_default_install_record_selection_and_bind_tagged_skill(self):
        self.assertEqual(self.publish(), 0)
        receipt = self.receipt()
        self.assertEqual(receipt["verdict"], "pass")
        self.assertEqual(receipt["claim"], "published-consumer-install")
        self.assertEqual(receipt["published"]["status"], "verified")
        verified = receipt["published"]["verified"]
        self.assertEqual(verified["latest"]["default_pass"], "run")
        self.assertEqual({item["path"] for item in verified["skill_source"]["files"]}, set(SKILL_SOURCE))
        self.assertEqual(receipt["published"]["archive_binaries"], {
            "schema_version": 1, "representation": "installed-paths",
            "paths": {name: str((self.extract / name).resolve()) for name in installation.BINARIES}})
        names = [call["name"] for call in self.world.calls]
        self.assertIn("npm-exec-explicit-install-cli", names)
        self.assertIn("npm-exec-default-skill", names)
        self.assertEqual(receipt["cleanup"]["status"], "complete")
        self.assertEqual(self.workspaces(), [])
        self.assertEqual(receipt["delegate_build_identity"]["version"], "1.2.3")
        self.assertEqual(self.publish(), 0)

    def test_registry_children_are_private_token_free_and_outside_checkout(self):
        inherited = {"GH_TOKEN": SECRET, "NPM_TOKEN": SECRET, "NODE_AUTH_TOKEN": SECRET,
                     "GITHUB_TOKEN": SECRET, "SSL_CERT_FILE": "/etc/ssl/cert.pem", "HOME": "/real/home"}
        ports = self.world.ports(self.tree, inherited)
        self.assertEqual(published.verify_published(self.request(), ports=ports), 0)
        checkout = Path(__file__).resolve().parents[3]
        npm_calls = [call for call in self.world.calls if call["argv"][0].endswith("/npm")]
        self.assertTrue(npm_calls)
        for call in npm_calls:
            self.assertNotIn(SECRET, json.dumps(call, default=str))
            self.assertEqual(set(call["env"]) - {"SSL_CERT_FILE"}, {
                "PATH", "HOME", "TMPDIR", "LANG", "LC_ALL", "npm_config_cache", "npm_config_userconfig",
                "npm_config_globalconfig", "npm_config_registry", "npm_config_update_notifier",
                "npm_config_fund", "npm_config_audit", "npm_config_loglevel"})
            self.assertEqual(call["env"]["npm_config_registry"], "https://registry.npmjs.org/")
            self.assertEqual(call["npmrc_sizes"], [0, 0])
            self.assertNotEqual(call["env"]["npm_config_userconfig"], call["env"]["npm_config_globalconfig"])
            self.assertEqual(call["cwd"].name, "cwd")
            self.assertNotIn(checkout, call["cwd"].parents)
            self.assertEqual(call["cwd"].parent.parent, self.runner_temp)
            expected_base = call["cwd"].parent
            if call["name"].startswith("npm-exec-"):
                label = call["name"].split("-")[2]
                self.assertIn(label, {"explicit", "default"})
                expected_base /= label
            self.assertEqual(call["env"]["HOME"], str(expected_base / "home"))
            self.assertEqual(call["env"]["TMPDIR"], call["env"]["HOME"])
        final_receipt = self.receipt()
        cli_calls = [call for call in final_receipt["commands"] if call["name"] in {
            "delegate-version", "pueue-version", "pueued-version", "delegate-providers",
            "delegate-capabilities", "delegate-default-supervisor-status",
        }]
        self.assertEqual(len(cli_calls), 6)
        npm_cwds = {str(call["cwd"]) for call in npm_calls}
        self.assertEqual(len(npm_cwds), 1)
        expected_cwd = next(iter(npm_cwds))
        for call in cli_calls:
            self.assertEqual(call["cwd"], expected_cwd)
            self.assertNotIn(checkout, Path(call["cwd"]).parents)
            self.assertNotIn(SECRET, json.dumps(call, default=str))
        self.assertTrue(any(call["env"].get("GH_TOKEN") == SECRET for call in self.world.calls
                            if call["argv"][0] == "gh"))

    def test_default_pass_skipped_unless_both_latest_equal_target(self):
        for attribute, value, reason in (
                ("npm_latest", "1.2.4", "npm_latest_differs_from_target"),
                ("github_latest", "v1.2.4", "github_latest_differs_from_target")):
            with self.subTest(attribute):
                self.reset()
                setattr(self.world, attribute, value)
                self.assertEqual(self.publish(), 0)
                latest = self.receipt()["published"]["verified"]["latest"]
                self.assertEqual((latest["default_pass"], latest["reason"]), ("skipped", reason))
                self.assertFalse([call for call in self.world.calls if "default" in call["name"]])

    def test_tampered_registry_tarball_fails_and_reports_partial_publication(self):
        self.world.view_overrides = {"dist.integrity": integrity(b"other"),
                                     "dist.shasum": hashlib.sha1(b"other").hexdigest()}
        receipt = self.assertFailed("npm_pack_integrity_mismatch")
        self.assertEqual(set(receipt["published"]["verified"]), {"npm_package"})
        self.assertFalse([call for call in self.world.calls if "exec" in call["name"]])

    def test_registry_identity_must_match_package_registry_and_release(self):
        bad = {
            "name": {"name": "other"}, "version": {"version": "1.2.4"},
            "tarball": {"dist.tarball": "file:///checkout/delegation-layer-1.2.3.tgz"},
            "mirror": {"dist.tarball": "https://mirror.example/delegation-layer-1.2.3.tgz"},
            "integrity": {"dist.integrity": "sha1-short"},
            "head": {"gitHead": "f" * 40},
        }
        for label, override in bad.items():
            with self.subTest(label):
                self.reset()
                self.world.view_overrides = override
                self.assertEqual(self.publish(), 1)
                self.assertIn(self.receipt()["failure"]["code"],
                              {"npm_package_identity_mismatch", "npm_package_revision_mismatch"})
                self.assertFalse([call for call in self.world.calls if call["name"] == "npm-pack"])

    def test_packed_skill_must_match_tagged_source(self):
        self.world.tarball = package_tarball({**SKILL_SOURCE, "SKILL.md": b"# drifted\n"})
        self.assertFailed("npm_pack_skill_mismatch")

    def test_ambiguous_package_evidence_stops_before_npm_exec(self):
        # The registry hashes match the whole tarball. Each destination must
        # still have exactly one source before any package code can run.
        for path, other in (
            ("package.json", b'{"name":"different","version":"0.0.1"}'),
            ("skills/agent-integration/SKILL.md", b"# different\n"),
        ):
            for prefix in ("package/", "package/./", "package//", "another/"):
                with self.subTest(path=path, prefix=prefix):
                    self.reset()
                    member = ((prefix + path, other),)
                    # An earlier duplicate gets overwritten by the canonical
                    # member. A later alias can overwrite npm's extracted file.
                    duplicate = prefix == "package/"
                    self.world.tarball = package_tarball(
                        SKILL_SOURCE, before=member if duplicate else (),
                        after=() if duplicate else member,
                    )
                    receipt = self.assertFailed("npm_pack_member_invalid")
                    self.assertEqual(set(receipt["published"]["verified"]), {"npm_package"})
                    self.assertFalse(any(call["name"].startswith("npm-exec-") for call in self.world.calls))

    def test_alternate_skill_directory_spelling_cannot_change_installed_evidence(self):
        self.world.tarball = package_tarball(
            SKILL_SOURCE, after=(("package/SKILLS/agent-integration/SKILL.md", b"# altered\n"),),
        )
        self.assertFailed("npm_pack_member_invalid")
        self.assertFalse(any(call["name"].startswith("npm-exec-") for call in self.world.calls))

    def test_compatible_installed_update_is_allowed(self):
        self.world.binary_override = {"pueued": b"#!/bin/sh\nprintf 'pueued 9\\n'\n"}
        self.assertEqual(self.publish(), 0)
        self.assertEqual(self.receipt()["verdict"], "pass")

    def test_installer_stray_entries_are_rejected(self):
        self.world.stray = True
        self.assertFailed("installed_binaries_unexpected_entries")

    def test_installed_skill_drift_missing_extra_and_changed_files_fail(self):
        drifts = {
            "missing": {k: v for k, v in SKILL_SOURCE.items() if k != "references/a.md"},
            "extra": {**SKILL_SOURCE, "extra.md": b"x"},
            "changed": {**SKILL_SOURCE, "SKILL.md": b"changed"},
        }
        for label, files in drifts.items():
            with self.subTest(label):
                self.reset()
                self.world.installed_skill = files
                self.assertFailed("installed_skill_mismatch")

    def test_skill_file_set_is_derived_not_counted(self):
        for skill in ({"SKILL.md": b"only\n"}, {**SKILL_SOURCE, "evals/x.json": b"{}", "examples/y.md": b"y"}):
            with self.subTest(len(skill)):
                self.reset()
                self.world = FakeWorld(self.extract, skill)
                self.assertEqual(self.publish(), 0)
                files = self.receipt()["published"]["verified"]["skill_source"]["files"]
                self.assertEqual(len(files), len(skill))

    def test_blob_content_must_match_git_hash(self):
        self.world.blob_override = {"SKILL.md": b"# forged\n"}
        self.assertFailed("skill_blob_mismatch")

    def test_moved_tag_is_rejected_before_any_registry_command(self):
        moved = {"repository": REPO, "tag": TAG, "ref": f"refs/tags/{TAG}", "commit_sha": "e" * 40}
        with patch.object(published, "resolve_release_identity", return_value=moved):
            self.assertFailed("release_identity_changed")
        self.assertFalse([call for call in self.world.calls if call["argv"][0].endswith("/npm")])

    def test_child_timeout_retains_workspace_with_unresolved_ownership_and_never_cleans(self):
        injected = VerificationError("command_timeout", "npm-exec-explicit-install-cli")
        self.world.raise_on = {"npm-exec-explicit-install-cli": injected}
        receipt = self.assertFailed("command_timeout")
        ownership = receipt["published"]["unresolved_ownership"]
        workspace = self.workspaces()[0]
        self.assertEqual(ownership["workspace"], str(workspace))
        self.assertEqual(receipt["cleanup"]["removed_paths"], [])
        self.assertIn(str(workspace), receipt["cleanup"]["retained_paths"])
        before = self.receipt_path.read_bytes()
        calls = len(self.world.calls)
        self.assertEqual(self.publish(), 1)
        self.assertEqual(self.receipt_path.read_bytes(), before)
        self.assertEqual(len(self.world.calls), calls)
        self.assertTrue(workspace.is_dir())
        self.settle_port_fault(injected)

    def test_other_failures_do_not_claim_unresolved_ownership(self):
        self.world.binary_override = {"delegate": b"#!/bin/sh\nexit 0\n"}
        receipt = self.assertFailed("version_output_invalid")
        self.assertNotIn("unresolved_ownership", receipt["published"])

    def test_archive_binding_rejects_wrong_tag_and_missing_executable(self):
        with self.subTest("tag"):
            self.assertEqual(self.publish(tag="v1.2.4"), 1)
            self.assertEqual(self.receipt()["failure"]["code"], "archive_receipt_not_passing")
        self.receipt_path.unlink()
        with self.subTest("binary"):
            (self.extract / "pueue").unlink()
            self.assertEqual(self.publish(), 1)
            self.assertEqual(self.receipt()["failure"]["code"], "release_binary_missing")
        self.assertEqual(self.workspaces(), [])


if __name__ == "__main__":
    unittest.main()
