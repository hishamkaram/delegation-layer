"""Require exact output and staging identities through faults and cleanup."""

from __future__ import annotations

import errno
import os
from typing import IO
import unittest
from unittest.mock import patch

from scripts.pueue_assets import distribution, publication, transfer
from scripts.pueue_assets.tests.fixture import InstallerFixture, KEY, archive
from scripts.pueue_assets.distribution import InstallError


class PublicationTests(InstallerFixture):
    def test_destination_closes_every_fd_and_joins_operation_and_close_faults(self) -> None:
        descriptors: list[int] = []
        close = os.close
        operation_fault = OSError("operation failed")
        close_fault = OSError("injected close fault after retiring handle")
        observed: BaseException | None = None
        faulted = False

        def close_once_with_fault(descriptor: int) -> None:
            nonlocal faulted
            close(descriptor)
            if not faulted:
                faulted = True
                raise close_fault

        try:
            with patch.object(publication.os, "close", side_effect=close_once_with_fault):
                try:
                    with publication.destination(self.output) as output:
                        descriptors = [output.lineage[0][0], *(child for _, _, child in output.lineage)]
                        raise operation_fault
                except BaseException as error:
                    observed = error
            for descriptor in descriptors:
                with self.assertRaises(OSError, msg="destination leaked a later acquired descriptor") as caught:
                    os.fstat(descriptor)
                self.assertEqual(caught.exception.errno, errno.EBADF)
            self.assertIsInstance(observed, BaseExceptionGroup)
            if isinstance(observed, BaseExceptionGroup):
                self.assertIn(operation_fault, observed.exceptions)
                self.assertTrue(any(isinstance(error, BaseExceptionGroup) and close_fault in error.exceptions
                                    for error in observed.exceptions))
        finally:
            for descriptor in descriptors:
                try:
                    os.fstat(descriptor)
                except OSError as error:
                    if error.errno != errno.EBADF:
                        raise
                else:
                    close(descriptor)

    def test_staging_replacement_is_preserved_and_original_handle_is_closed(self) -> None:
        stage: int | None = None
        observed: InstallError | None = None
        try:
            with publication.destination(self.output) as output:
                with patch.object(publication.secrets, "token_hex", return_value="owned"):
                    try:
                        with publication.staging(output) as descriptor:
                            stage = descriptor
                            os.rename(".pueue-install-owned", "renamed-owned", src_dir_fd=output.fd, dst_dir_fd=output.fd)
                            os.mkdir(".pueue-install-owned", 0o700, dir_fd=output.fd)
                            foreign = os.stat(".pueue-install-owned", dir_fd=output.fd, follow_symlinks=False)
                    except InstallError as error:
                        observed = error
                replacement = self.output / ".pueue-install-owned"
                self.assertTrue(replacement.is_dir(), "cleanup deleted a foreign replacement directory")
                self.assertTrue(os.path.samestat(foreign, replacement.stat()))
                self.assertIsNotNone(observed, "stage replacement falsely reported successful cleanup")
                self.assertIn("identity changed", str(observed))
                self.assertIsNotNone(stage)
                if stage is not None:
                    with self.assertRaises(OSError) as caught:
                        os.fstat(stage)
                    self.assertEqual(caught.exception.errno, errno.EBADF)
        finally:
            if stage is not None:
                try:
                    os.fstat(stage)
                except OSError as error:
                    if error.errno != errno.EBADF:
                        raise
                else:
                    os.close(stage)

    def test_symlink_destinations_refuse_but_parent_alias_and_hardlink_are_safe(self) -> None:
        outside = self.root / "outside"
        outside.mkdir()
        self.output.symlink_to(outside, target_is_directory=True)
        with self.fetched(archive()) as calls:
            with self.assertRaises(InstallError):
                publication.install_pair(self.output, *KEY)
            self.assertEqual(calls, [])
        self.output.unlink()
        self.output.mkdir()
        other_file = outside / "file"
        other_file.write_bytes(b"outside file")
        (self.output / "pueue").symlink_to(other_file)
        with self.fetched(archive()):
            with self.assertRaises(InstallError):
                publication.install_pair(self.output, *KEY)
        (self.output / "pueue").unlink()
        os.link(other_file, self.output / "pueue")
        alias = self.root / "parent-alias"
        alias.symlink_to(self.root, target_is_directory=True)
        with self.fetched(archive()):
            publication.install_pair(alias / "output", *KEY)
        self.assertEqual(other_file.read_bytes(), b"outside file")
        self.assert_installed("pueue")
        self.assert_clean()

    def test_failures_and_interruption_remove_owned_staging(self) -> None:
        self.existing()
        for failure in (OSError("network failed"), KeyboardInterrupt()):
            with self.subTest(failure=type(failure).__name__), \
                    patch.object(transfer, "download_archive", side_effect=failure):
                with self.assertRaises(type(failure)):
                    publication.install_pair(self.output, *KEY)
                self.assert_clean()
        with self.fetched(archive()), patch.object(publication.os, "replace", side_effect=OSError("publish failed")):
            with self.assertRaisesRegex(InstallError, "installation may be partial"):
                publication.install_pair(self.output, *KEY)
        self.assertEqual((self.output / "pueue").read_bytes(), b"previous pueue")
        self.assert_clean()

    def test_changed_destination_identity_or_target_refuses_before_publish(self) -> None:
        self.existing()
        outside = self.root / "outside"
        outside.write_bytes(b"outside data")
        data = archive()

        def replace_target(url: str, target: IO[bytes]) -> None:
            target.write(data)
            (self.output / "pueue").unlink()
            (self.output / "pueue").symlink_to(outside)

        with self.fetched(data), patch.object(transfer, "download_archive", side_effect=replace_target):
            with self.assertRaises(InstallError):
                publication.install_pair(self.output, *KEY)
        self.assertEqual(outside.read_bytes(), b"outside data")
        self.assertEqual((self.output / "pueued").read_bytes(), b"previous pueued")
        self.assert_clean()
        (self.output / "pueue").unlink()
        moved = self.root / "moved-output"

        def replace_directory(url: str, target: IO[bytes]) -> None:
            target.write(data)
            self.output.rename(moved)
            self.output.mkdir()

        with self.fetched(data), patch.object(transfer, "download_archive", side_effect=replace_directory):
            with self.assertRaisesRegex(InstallError, "identity changed"):
                publication.install_pair(self.output, *KEY)
        self.assertEqual(list(self.output.iterdir()), [])
        self.assertEqual(list(moved.glob(".pueue-install-*")), [])
        self.assertEqual((moved / "pueued").read_bytes(), b"previous pueued")

    def test_special_output_target_refuses_without_downloading(self) -> None:
        self.output.mkdir()
        os.mkfifo(self.output / "pueue")
        with self.fetched(archive()) as calls:
            with self.assertRaises(InstallError):
                publication.install_pair(self.output, *KEY)
            self.assertEqual(calls, [])

    def test_second_staged_member_failure_preserves_existing_pair(self) -> None:
        self.existing()
        with self.fetched(archive()), patch.object(publication.os, "fchmod", side_effect=[None, OSError("second member failed")]):
            with self.assertRaisesRegex(OSError, "second member"):
                publication.install_pair(self.output, *KEY)
        for role in distribution.PAIR:
            self.assertEqual((self.output / role).read_bytes(), b"previous " + role.encode())
        self.assert_clean()

    def test_second_publication_failure_reports_partial_pair_and_cleans_stage(self) -> None:
        self.existing()
        replace = os.replace

        def fail_second(source: str, target: str, *, src_dir_fd: int, dst_dir_fd: int) -> None:
            if target == "pueued":
                raise OSError("second publication failed")
            replace(source, target, src_dir_fd=src_dir_fd, dst_dir_fd=dst_dir_fd)

        with self.fetched(archive()), patch.object(publication.os, "replace", side_effect=fail_second):
            with self.assertRaisesRegex(InstallError, "installation may be partial"):
                publication.install_pair(self.output, *KEY)
        self.assert_installed("pueue")
        self.assertEqual((self.output / "pueued").read_bytes(), b"previous pueued")
        self.assert_clean()


if __name__ == "__main__":
    unittest.main()
