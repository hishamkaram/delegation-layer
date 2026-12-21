"""Install a supported archive only after exact validation."""

import hashlib
import io
from pathlib import Path
import tarfile
import tempfile
import unittest
from unittest import mock

from scripts.maintainability.static import shellcheck, runtime


class ShellCheckInstallationTests(unittest.TestCase):
    def test_checksum_failure_precedes_archive_read_and_installation(self):
        archive = shellcheck_archive(b"approved executable")
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            (root / "bin").mkdir()
            installed = root / "bin/shellcheck"
            installed.write_bytes(b"#!/bin/sh\nprintf '%s\\n' 'existing executable'\n")
            installed.chmod(0o755)
            before = installed.stat()
            with mock.patch.object(runtime, "ROOT", root), mock.patch.object(
                    shellcheck, "shellcheck_target", return_value=("fixture.tar.gz", digest(archive))), mock.patch.object(
                    runtime, "checked", side_effect=download_fixture(b"corrupt archive")), mock.patch.object(
                    shellcheck.tarfile, "open") as open_archive, mock.patch.object(shellcheck.shutil, "copy2") as copy:
                with self.assertRaisesRegex(ValueError, "checksum mismatch"):
                    shellcheck.install_shellcheck()
            open_archive.assert_not_called()
            copy.assert_not_called()
            after = installed.stat()
            self.assertEqual((after.st_dev, after.st_ino, after.st_mode, after.st_size, after.st_mtime_ns),
                             (before.st_dev, before.st_ino, before.st_mode, before.st_size, before.st_mtime_ns))
            runtime.require_banner([str(installed)], "existing executable")

    def test_supported_archives_install_only_the_verified_executable(self):
        targets = (
            ("Linux", "amd64", "linux.x86_64", "x86_64"),
            ("Linux", "aarch64", "linux.aarch64", "aarch64"),
            ("Darwin", "x86_64", "darwin.x86_64", "x86_64"),
            ("Darwin", "arm64", "darwin.aarch64", "aarch64"),
        )
        for system, machine, suffix, architecture in targets:
            with self.subTest(system=system, machine=machine), tempfile.TemporaryDirectory() as directory:
                root = Path(directory)
                (root / "bin").mkdir()
                marker = f"executable for {system}/{machine}"
                executable = f"#!/bin/sh\nprintf '%s\\n' '{marker}'\n".encode()
                archive = shellcheck_archive(executable)
                with mock.patch.object(runtime, "ROOT", root), mock.patch.object(
                        shellcheck.platform, "system", return_value=system), mock.patch.object(
                        shellcheck.platform, "machine", return_value=machine), mock.patch.dict(
                        shellcheck.SHELLCHECK_DIGESTS, {(system, architecture): digest(archive)}), mock.patch.object(
                        runtime, "checked", side_effect=download_fixture(archive)) as download:
                    shellcheck.install_shellcheck()
                installed = root / "bin/shellcheck"
                runtime.require_banner([str(installed)], marker)
                self.assertEqual(installed.stat().st_mode & 0o777, 0o755)
                command = download.call_args.args[0]
                self.assertTrue(command[1].endswith(f"/shellcheck-v0.11.0.{suffix}.tar.gz"))

    def test_missing_archive_member_is_an_actionable_failure(self):
        archive = shellcheck_archive(b"unrelated", member="unexpected-file")
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            (root / "bin").mkdir()
            with mock.patch.object(runtime, "ROOT", root), mock.patch.object(
                    shellcheck, "shellcheck_target", return_value=("fixture.tar.gz", digest(archive))), mock.patch.object(
                    runtime, "checked", side_effect=download_fixture(archive)):
                with self.assertRaisesRegex(ValueError, "executable"):
                    shellcheck.install_shellcheck()
            self.assertFalse((root / "bin/shellcheck").exists())

    def test_unsupported_host_does_not_download(self):
        with mock.patch.object(shellcheck.platform, "system", return_value="Windows"), mock.patch.object(
                shellcheck.platform, "machine", return_value="AMD64"), mock.patch.object(runtime, "checked") as download:
            with self.assertRaisesRegex(ValueError, "unsupported ShellCheck host"):
                shellcheck.install_shellcheck()
        download.assert_not_called()


def shellcheck_archive(executable: bytes, *, member: str = "shellcheck-v0.11.0/shellcheck") -> bytes:
    output = io.BytesIO()
    with tarfile.open(fileobj=output, mode="w:gz") as archive:
        info = tarfile.TarInfo(member)
        info.size = len(executable)
        info.mode = 0o755
        archive.addfile(info, io.BytesIO(executable))
    return output.getvalue()


def download_fixture(data: bytes):
    def download(command: list[str], *, environment=None) -> None:
        if Path(command[0]).name != "download-tool-archive.sh" or len(command) != 4:
            raise AssertionError("archive fixture received a non-download command")
        if command[3] != str(32 * 1024 * 1024):
            raise AssertionError("ShellCheck archive fixture requires its explicit byte bound")
        Path(command[2]).write_bytes(data)
    return download


def digest(data: bytes) -> str:
    return hashlib.sha256(data).hexdigest()


if __name__ == "__main__":
    unittest.main()
