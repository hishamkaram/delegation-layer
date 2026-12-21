"""Release archive integrity, platform selection and verified extraction."""

from dataclasses import replace
import hashlib
import io
import os
from pathlib import Path
import tarfile
import tempfile
import unittest
from unittest.mock import patch

from scripts.acceptance.private_cli import installation
from scripts.acceptance.private_cli.scheduler import releases


class UpgradeReleaseTests(unittest.TestCase):
    def test_release_selection_pins_both_schema_generations_and_all_native_archives(self):
        self.assertEqual([(r.version, r.schema) for r in releases.RELEASES], [("0.4.2", 1), ("0.5.1", 2)])
        for release in releases.RELEASES:
            for system in ("Linux", "Darwin"):
                for machine in ("x86_64", "arm64"):
                    name, digest = release.asset(system, machine)
                    self.assertIn(release.version, name)
                    self.assertEqual(len(digest), 64)
            with self.assertRaisesRegex(RuntimeError, "support"):
                release.asset("Windows", "x86_64")

    def test_archive_integrity_rejects_changed_download_before_extraction(self):
        with tempfile.TemporaryFile() as target:
            def download(_url, stream, _limit, **_options):
                stream.write(b"different archive bytes")
            with patch.object(releases.github_release_asset, "download_asset", side_effect=download):
                with self.assertRaisesRegex(RuntimeError, "integrity"):
                    releases.verified_download("https://example.invalid/archive", target, "0" * 64, 128)

    def test_transport_receives_only_explicit_download_token_without_recording_it(self):
        content = b"controlled archive bytes"
        secret = "PRIVATE_DOWNLOAD_TOKEN_CANARY"
        def download(_url, stream, _limit, *, token):
            self.assertEqual(token, secret)
            stream.write(content)
        with tempfile.TemporaryFile() as target, patch.dict(os.environ, {releases.github_release_asset.TOKEN_ENV: secret}), patch.object(releases.github_release_asset, "download_asset", side_effect=download):
            releases.verified_download("https://example.invalid/archive", target, hashlib.sha256(content).hexdigest(), 128)
            self.assertEqual(target.read(), content)

    def bundle(self, *, bad=""):
        stream = io.BytesIO()
        with tarfile.open(fileobj=stream, mode="w:gz") as bundle:
            for name in releases.MEMBERS:
                item = tarfile.TarInfo("../delegate" if bad == "path" and name == "delegate" else name)
                item.mode = 0o755
                data = b"fixture executable input"
                item.size = len(data)
                if bad == "symlink" and name == "delegate":
                    item.type = tarfile.SYMTYPE
                    item.linkname = "/private/unowned"
                    item.size = 0
                bundle.addfile(item, io.BytesIO(data))
            if bad == "duplicate":
                item = tarfile.TarInfo("delegate")
                item.mode, item.size = 0o755, 1
                bundle.addfile(item, io.BytesIO(b"x"))
        stream.seek(0)
        return stream

    def test_distribution_extraction_validates_entire_inventory_before_writing(self):
        for fault in ("path", "symlink", "duplicate"):
            with self.subTest(fault=fault), tempfile.TemporaryDirectory() as directory:
                path = Path(directory)
                with self.assertRaises(RuntimeError):
                    releases.extract_pair(self.bundle(bad=fault), path)
                self.assertEqual(list(path.iterdir()), [])

    def test_distribution_extraction_selects_pair_without_executable_digest(self):
        with tempfile.TemporaryDirectory() as directory:
            path = Path(directory)
            with patch.object(releases.hashlib, "sha256", side_effect=AssertionError("no installed executable digest")):
                releases.extract_pair(self.bundle(), path)
            self.assertEqual({p.name for p in path.iterdir()}, {"delegate", "delegate-run"})
            self.assertEqual((path / "delegate").stat().st_mode & 0o777, 0o700)
            with self.assertRaisesRegex(RuntimeError, "occupied"):
                releases.extract_pair(self.bundle(), path)

    def test_release_receipt_is_published_only_after_verified_extraction(self):
        archive = self.bundle().getvalue()
        release = releases.RELEASES[0]
        asset, _ = release.asset("Linux", "x86_64")
        digest = hashlib.sha256(archive).hexdigest()
        checksums = (digest + "  " + asset + "\n").encode()
        selected = replace(release, checksums_sha256=hashlib.sha256(checksums).hexdigest(),
                           archives=(("linux", "amd64", digest),))
        evidence = {}
        with tempfile.TemporaryDirectory() as directory:
            def download(url, target, _limit, **_options):
                target.write(checksums if url.endswith("checksums.txt") else archive)
            with patch.object(releases.platform, "system", return_value="Linux"), patch.object(releases.platform, "machine", return_value="x86_64"), patch.object(releases.github_release_asset, "download_asset", side_effect=download):
                releases.ReleaseInstaller(selected, evidence)(Path(directory))
        self.assertEqual(evidence["archive_sha256"], digest)
        self.assertEqual(evidence["source_commit"], release.commit)
        self.assertNotIn("delegate_sha256", evidence)

    def test_candidate_version_is_explicit_and_invalid_linker_values_are_rejected(self):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            with self.assertRaises(ValueError):
                installation.build_candidate_pair(root, root, version="0.6.1 -X injected")
            with patch.object(installation, "require_source_root", return_value=root), patch.object(installation, "_install_command") as command, patch.object(installation.os, "access", return_value=True), patch.object(Path, "is_file", return_value=True):
                installation.build_candidate_pair(root, root, version="0.6.1")
            self.assertEqual(command.call_count, 2)
            for call in command.call_args_list:
                self.assertIn("-X main.version=0.6.1", call.args[0])
