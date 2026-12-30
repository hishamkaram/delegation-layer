"""Exact release archive bytes, CLI behavior and terminal receipts."""

import hashlib
import os
from pathlib import Path
import platform
import shutil
import sys
import unittest
from argparse import Namespace
from unittest.mock import patch

if __package__ in (None, ""):
    sys.path.insert(0, str(Path(__file__).resolve().parents[3]))

from scripts.release_verification import installation
from scripts.release_verification.archive import location as gate_location
from scripts.release_verification.transport import repeat
from scripts.acceptance.evidence import source as release_commands
from scripts.release_tests.archive.fixture import ArchiveCase, TAG, REVISION, RELEASE_COMMIT, SECRET


class ReleaseArchiveVerificationTests(ArchiveCase):
    def test_success_binds_exact_archive_binaries_and_default_path(self):
        self.assertEqual(self.verify(), 0)
        terminal_bytes = self.receipt_path.read_bytes()
        self.assertEqual(self.verify(), 0)
        self.assertEqual(self.receipt_path.read_bytes(), terminal_bytes)
        receipt = self.load_receipt()
        self.assertEqual(receipt["verdict"], "pass")
        self.assertEqual(receipt["tag"], TAG)
        self.assertEqual(receipt["package_version"], "1.2.3")
        self.assertEqual(receipt["artifact"]["archive_sha256"], hashlib.sha256(
            (self.assets / self.archive_name).read_bytes()
        ).hexdigest())
        self.assertEqual(len(receipt["artifact"]["checksums_sha256"]), 64)
        self.assertEqual(receipt["platform"]["os"], platform.system() if platform.system() == "Linux" else "Darwin")
        self.assertTrue(receipt["platform"]["kernel"])
        self.assertIn(receipt["platform"]["arch"], ("amd64", "arm64"))
        self.assertEqual(set(receipt["binaries"]), set(installation.BINARIES))
        for name, binary in receipt["binaries"].items():
            self.assertEqual(Path(binary["path"]).resolve(), (self.extract / name).resolve())
            self.assertNotIn("sha256", binary)
        self.assertEqual(receipt["delegate_build_identity"]["version"], "1.2.3")
        self.assertEqual(receipt["default_path_observation"]["observed_state"], "not_initialized")
        self.assertEqual(receipt["default_path_observation"]["explicit_path_overrides"], [])
        self.assertEqual(receipt["default_path_observation"]["path_source"], "PATH")
        self.assertEqual(receipt["default_path_observation"]["command_name"], "delegate-default-supervisor-status")
        self.assertTrue(all(row["exit_code"] == 0 for row in receipt["commands"]))
        self.assertTrue(receipt["unresolved_limits"])
        self.assertEqual(receipt["cleanup"]["status"], "retained-for-native-acceptance")
        home = receipt["default_path_observation"]["isolated_home"]
        self.assertIn(home, receipt["cleanup"]["removed_paths"])
        self.assertFalse(Path(home).exists())
        for identity in receipt["cleanup"]["directory_identities"].values():
            self.assertIn("parent", identity)
            self.assertIn("parent_device", identity)
            self.assertIn("parent_inode", identity)
        self.assertEqual(receipt["source_revision"], REVISION)
        self.assertEqual(receipt["harness_revision"], REVISION)
        self.assertEqual(receipt["release_revision"], RELEASE_COMMIT)
        self.assertEqual(receipt["release_identity"], {
            "repository": "owner/repository", "tag": TAG,
            "ref": f"refs/tags/{TAG}", "commit_sha": RELEASE_COMMIT,
        })
        ref_command = next(row for row in receipt["commands"] if row["name"] == "github-release-ref")
        self.assertEqual(ref_command["exit_code"], 0)
        self.assertEqual(len(receipt["source_harness"]["sha256"]), 64)
        fingerprint_paths = {item["path"] for item in receipt["source_harness"]["files"]}
        self.assertIn("scripts/acceptance/native/cli.py", fingerprint_paths)
        self.assertIn("scripts/acceptance/tasks/operations.py", fingerprint_paths)
        self.assertIn("scripts/acceptance/inspections/history.py", fingerprint_paths)
        self.assertIn("scripts/acceptance/inspections/inventory.py", fingerprint_paths)
        self.assertIn("scripts/acceptance/processes/operations.py", fingerprint_paths)
        self.assertIn("scripts/acceptance/processes/control/capture.py", fingerprint_paths)
        self.assertIn("scripts/acceptance/processes/control/run.py", fingerprint_paths)
        self.assertIn("scripts/acceptance/processes/control/contracts.py", fingerprint_paths)
        self.assertIn("scripts/acceptance/processes/environment.py", fingerprint_paths)
        self.assertIn("scripts/acceptance/directories/operations.py", fingerprint_paths)

    def test_checksum_mismatch_finalizes_receipt_and_retains_assets(self):
        (self.assets / "checksums.txt").write_text(f"{'0' * 64}  {self.archive_name}\n", encoding="ascii")
        self.assertEqual(self.verify(), 1)
        receipt = self.load_receipt()
        self.assertEqual(receipt["failure"]["code"], "archive_checksum_mismatch")
        self.assertEqual(receipt["verdict"], "fail")
        self.assertTrue(self.assets.exists())
        self.assertFalse(list(self.root.glob(".*.tmp")))
        terminal_bytes = self.receipt_path.read_bytes()
        digest = hashlib.sha256((self.assets / self.archive_name).read_bytes()).hexdigest()
        (self.assets / "checksums.txt").write_text(
            f"{digest}  {self.archive_name}\n", encoding="ascii",
        )
        self.assertEqual(self.verify(), 1)
        self.assertEqual(self.receipt_path.read_bytes(), terminal_bytes)

    def test_archive_path_mismatch_is_rejected(self):
        wrong_name = "delegation-layer_1.2.3_Wrong_amd64.tar.gz"
        (self.assets / self.archive_name).rename(self.assets / wrong_name)
        checksum = self.assets / "checksums.txt"
        digest = hashlib.sha256((self.assets / wrong_name).read_bytes()).hexdigest()
        checksum.write_text(f"{digest}  {wrong_name}\n", encoding="ascii")
        self.assertEqual(self.verify(), 1)
        self.assertEqual(self.load_receipt()["failure"]["code"], "archive_path_mismatch")

    def test_delegate_version_mismatch_is_rejected(self):
        self.write_archive(version="9.8.7")
        self.assertEqual(self.verify(), 1)
        receipt = self.load_receipt()
        self.assertEqual(receipt["failure"]["code"], "delegate_version_mismatch")
        self.assertEqual(receipt["delegate_build_identity"]["version"], "9.8.7")

    def test_missing_binary_is_rejected_with_terminal_receipt(self):
        self.write_archive(missing=("delegate-run",))
        self.assertEqual(self.verify(), 1)
        receipt = self.load_receipt()
        self.assertEqual(receipt["failure"]["code"], "release_binary_missing")
        self.assertEqual(receipt["failure"]["stage"], "extract-archive")
        self.assertEqual(receipt["verdict"], "fail")

    def test_cli_command_failure_exit_code_is_recorded(self):
        script = self.binary_script("delegate", "1.2.3").replace(
            "providers) printf", "providers) exit 17 ;;\n  providers_old) printf"
        )
        self.replace_delegate_script(script)
        self.assertEqual(self.verify(), 1)
        receipt = self.load_receipt()
        self.assertEqual(receipt["failure"]["code"], "command_failed")
        command = next(row for row in receipt["commands"] if row["name"] == "delegate-providers")
        self.assertEqual(command["exit_code"], 17)

    def prepare_smoke(self, *, dropped: bool = False) -> tuple[Path, Path, Path]:
        """Publish this archive through a fake ``gh``; ``dropped`` cuts the first try of every command."""
        source = self.root / "download-source"
        source.mkdir()
        shutil.copy2(self.assets / self.archive_name, source / self.archive_name)
        shutil.copy2(self.assets / "checksums.txt", source / "checksums.txt")
        smoke_runner = self.root / "smoke-runner"
        smoke_runner.mkdir()
        destination = smoke_runner / "delegation-layer-release"
        extract_dir = destination / "extracted"
        self.receipt_path = self.root / "smoke-receipt.json"
        gh = self.fake_bin / "gh"
        archive = destination / self.archive_name
        drop = (
            "printf '%s\\n' \"$1 $2\" >>\"$0.calls\"\n"
            "if [ \"$(grep -cxF \"$1 $2\" \"$0.calls\")\" -eq 1 ]; then\n"
            f"  [ \"$1\" != release ] || printf 'PK cut' >'{archive}'\n"
            "  printf 'unexpected EOF\\n' >&2\n  exit 1\nfi\n"
            # The real command refuses to replace a file unless it is told to.
            f"case \"$*\" in *--clobber*) ;; *) [ ! -e '{archive}' ] || exit 1 ;; esac\n"
        ) if dropped else ""
        gh.write_text(
            "#!/bin/sh\n" + drop +
            "case \"$*\" in\n"
            "  *'git/ref/tags/v1.2.3'*) printf 'refs/tags/v1.2.3\\tcommit\\t" + RELEASE_COMMIT + "\\n' ;;\n"
            "  *'git/tags/'*) printf 'commit\\t" + RELEASE_COMMIT + "\\n' ;;\n"
            "esac\n"
            "if [ \"$1\" = release ] && [ \"$2\" = download ]; then\n"
            f"  mkdir -p '{destination}'\n"
            f"  cp '{source / self.archive_name}' '{destination / self.archive_name}'\n"
            f"  cp '{source / 'checksums.txt'}' '{destination / 'checksums.txt'}'\n"
            "fi\nexit 0\n",
            encoding="utf-8",
        )
        gh.chmod(0o755)
        return smoke_runner, destination, extract_dir

    def test_an_interrupted_release_read_and_download_start_again(self):
        smoke_runner, destination, extract_dir = self.prepare_smoke(dropped=True)
        with patch.dict(os.environ, {"RUNNER_TEMP": str(smoke_runner)}), patch.object(repeat, "sleep") as pause:
            self.assertEqual(self.verify(mode="archive-smoke", assets_dir=destination, extract_dir=extract_dir), 0)
        self.assertEqual([call.args for call in pause.call_args_list], [(1,), (1,)])
        rows = [(row["stage"], row["category"]) for row in self.load_receipt()["github_source_reads"]]
        self.assertEqual(rows, [(stage, category) for stage in ("github-release-ref", "github-release-download")
                                for category in ("connection_error", "command_succeeded")])

    def test_successful_archive_smoke_cleans_owned_assets_and_extraction(self):
        smoke_runner, destination, extract_dir = self.prepare_smoke()
        with patch.dict(os.environ, {"RUNNER_TEMP": str(smoke_runner)}):
            result = self.verify(mode="archive-smoke", assets_dir=destination, extract_dir=extract_dir)
        self.assertEqual(result, 0)
        receipt = self.load_receipt()
        self.assertEqual(receipt["cleanup"]["status"], "complete")
        self.assertFalse(destination.exists())
        self.assertEqual(receipt["verdict"], "pass")
        terminal = self.receipt_path.read_bytes()
        with patch.dict(os.environ, {"RUNNER_TEMP": str(smoke_runner)}):
            replay = self.verify(
                mode="archive-smoke", assets_dir=destination, extract_dir=extract_dir,
            )
        self.assertEqual(replay, 0)
        self.assertEqual(self.receipt_path.read_bytes(), terminal)

    def test_receipt_redacts_command_output_and_environment_secrets(self):
        self.write_archive(extra_secret=True)
        self.assertEqual(self.verify(), 0)
        raw = self.receipt_path.read_text(encoding="utf-8")
        self.assertNotIn(SECRET, raw)
        self.assertNotIn("GH_TOKEN", raw)
        self.assertNotIn("message", raw)

    def test_command_stops_at_output_bound_during_execution(self):
        receipt = {"commands": []}
        with self.assertRaises(release_commands.VerificationError) as raised:
            release_commands.command(
                receipt, "oversized-output", [sys.executable, "-c",
                f"import sys; sys.stdout.buffer.write(b'x' * {release_commands.MAX_OUTPUT + 1})"],
                os.environ.copy(), capture=True, timeout=5,
            )
        self.assertEqual(raised.exception.code, "command_output_exceeded")
        self.assertEqual(len(receipt["commands"]), 1)
        self.assertLessEqual(len(receipt["commands"][0]), 4)

    def test_release_paths_reject_parent_components_before_resolution(self):
        with self.assertRaises(release_commands.VerificationError) as raised:
            gate_location.release_paths(Namespace(
                assets_dir=str(self.runner_temp / "delegation-layer-release" / ".." / "other"),
                extract_dir=str(self.extract),
            ), self.receipt_path)
        self.assertEqual(raised.exception.code, "unsafe_release_paths")


if __name__ == "__main__":
    unittest.main()
