"""Reject unpinned, malformed and excessive archives before publication."""

from __future__ import annotations

import hashlib
import tarfile
import unittest
from unittest.mock import patch

from scripts.pueue_assets import distribution, integrity, publication
from scripts.pueue_assets.tests.fixture import InstallerFixture, KEY, PAYLOADS, archive, member
from scripts.pueue_assets.distribution import InstallError


class ArchiveTests(InstallerFixture):
    def test_digest_mismatch_refuses_before_parsing_and_preserves_outputs(self) -> None:
        self.existing()
        with self.fetched(archive(), digest="0" * 64), patch.object(publication, "stage_pair") as parse:
            with self.assertRaisesRegex(InstallError, "checksum mismatch"):
                publication.install_pair(self.output, *KEY)
        parse.assert_not_called()
        for role in distribution.PAIR:
            self.assertEqual((self.output / role).read_bytes(), b"previous " + role.encode())
        self.assert_clean()

    def test_malformed_archives_preserve_both_existing_outputs(self) -> None:
        valid = [member(name, data) for name, data in PAYLOADS.items()]
        cases = {
            "missing": valid[1:], "duplicate": [*valid, valid[0]],
            "traversal": [member("../pueue", b"x"), *valid[1:]],
            "alias": [member("./pueue", b"x"), *valid[1:]],
            "absolute": [member("/pueue", b"x"), *valid[1:]],
            "symlink": [member("pueue", b"", kind=tarfile.SYMTYPE), *valid[1:]],
            "hardlink": [member("pueue", b"", kind=tarfile.LNKTYPE), *valid[1:]],
            "fifo": [member("pueue", b"", kind=tarfile.FIFOTYPE), *valid[1:]],
            "directory": [member("pueue", b"", kind=tarfile.DIRTYPE), *valid[1:]],
            "sparse": [member("pueue", b"x", kind=tarfile.GNUTYPE_SPARSE), *valid[1:]],
            "pax": [member("pueue", b"", kind=tarfile.XHDTYPE), *valid[1:]],
            "empty": [member("pueue", b""), *valid[1:]],
            "nonexec": [member("pueue", b"x", mode=0o644), *valid[1:]],
            "daemon nonexec": [valid[0], member("pueued", b"x", mode=0o644), *valid[2:]],
            "specialmode": [member("pueue", b"x", mode=0o4755), *valid[1:]],
            "oversize": [member("pueue", b"x", size=distribution.MAX_SELECTED + 1), *valid[1:]],
            "other oversize": [*valid[:2], member("delegate", b"x", size=distribution.MAX_OTHER + 1), valid[3]],
            "unknown": [*valid, member("license-unknown", b"x")],
        }
        self.existing()
        for name, entries in cases.items():
            with self.subTest(name=name), self.fetched(archive(entries)):
                with self.assertRaises((InstallError, tarfile.TarError)):
                    publication.install_pair(self.output, *KEY)
                for role in distribution.PAIR:
                    self.assertEqual((self.output / role).read_bytes(), b"previous " + role.encode())
                self.assert_clean()

    def test_truncation_trailing_data_and_gzip_crc_fail_without_publish(self) -> None:
        good = archive()
        broken_crc = bytearray(good)
        broken_crc[-8] ^= 1
        self.existing()
        for data in (good[:-8], bytes(broken_crc), archive(tail=bytes(1024) + b"nonzero"),
                     archive([member("pueue", b"x", size=4096)], tail=b"")):
            with self.subTest(size=len(data)), self.fetched(data):
                with self.assertRaises((InstallError, OSError, EOFError)):
                    publication.install_pair(self.output, *KEY)
                self.assertEqual((self.output / "pueue").read_bytes(), b"previous pueue")
                self.assert_clean()

    def test_only_whole_archive_bytes_are_hashed_and_no_command_executes(self) -> None:
        self.existing()
        data = archive()
        original_hash = hashlib.sha256
        observed: list[bytes] = []

        class ArchiveHash:
            def __init__(self) -> None:
                self.digest = original_hash()

            def update(self, chunk: bytes) -> None:
                observed.append(chunk)
                self.digest.update(chunk)

            def hexdigest(self) -> str:
                return self.digest.hexdigest()

        with self.fetched(data), patch.object(integrity.hashlib, "sha256", side_effect=ArchiveHash), \
                patch("subprocess.Popen", side_effect=AssertionError("must not execute")), \
                patch("os.system", side_effect=AssertionError("must not execute")):
            publication.install_pair(self.output, *KEY)
        self.assertEqual(b"".join(observed), data)
        self.assert_clean()

    def test_download_and_expansion_are_bounded(self) -> None:
        with patch.object(distribution, "MAX_ARCHIVE", 8):
            with self.fetched(b"x" * 9):
                with self.assertRaisesRegex(InstallError, "oversized"):
                    publication.install_pair(self.output, *KEY)
        with self.fetched(archive()), patch.object(distribution, "MAX_TAR", 8):
            with self.assertRaisesRegex(InstallError, "bound"):
                publication.install_pair(self.output, *KEY)
        self.assert_clean()


if __name__ == "__main__":
    unittest.main()
