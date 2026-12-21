"""Build synthetic distributions with pinned transport and an isolated destination."""

from __future__ import annotations

from collections.abc import Generator
from contextlib import contextmanager
import gzip
import hashlib
import stat
import subprocess
from pathlib import Path
import tarfile
import tempfile
from typing import IO
import unittest
from unittest.mock import patch

from scripts.pueue_assets import distribution, transfer


PAYLOADS = {
    "pueue": b'#!/bin/sh\n[ "${1-}" = --version ] || exit 64\nprintf "%s\\n" "pueue 4.0.4"\n',
    "pueued": b'#!/bin/sh\n[ "${1-}" = --version ] || exit 64\nprintf "%s\\n" "pueued 4.0.4"\n',
    "delegate": b"old delegate MUST NOT be installed", "delegate-run": b"old runner MUST NOT be installed",
}
KEY = ("linux", "amd64")


def member(name: str, data: bytes, *, kind: bytes = tarfile.REGTYPE,
           mode: int = 0o755, size: int | None = None) -> bytes:
    header = tarfile.TarInfo(name)
    header.size = len(data) if size is None else size
    header.mode, header.type = mode, kind
    if kind in {tarfile.SYMTYPE, tarfile.LNKTYPE}:
        header.linkname = "pueue"
    return header.tobuf(format=tarfile.USTAR_FORMAT) + data + bytes((-len(data)) % 512)


def archive(entries: list[bytes] | None = None, *, tail: bytes = bytes(1024)) -> bytes:
    if entries is None:
        entries = [member(name, data) for name, data in PAYLOADS.items()]
    return gzip.compress(b"".join(entries) + tail, mtime=0)


class InstallerFixture(unittest.TestCase):
    def setUp(self) -> None:
        self.temporary = tempfile.TemporaryDirectory(prefix="pueue-archive-unit-")
        self.addCleanup(self.temporary.cleanup)
        self.root = Path(self.temporary.name).resolve()
        self.output = self.root / "output"

    @contextmanager
    def fetched(self, data: bytes, *, digest: str | None = None) -> Generator[list[str], None, None]:
        calls: list[str] = []
        expected = digest if digest is not None else hashlib.sha256(data).hexdigest()

        def download(url: str, target: IO[bytes]) -> None:
            calls.append(url)
            target.write(data)

        with patch.object(distribution, "ARCHIVE_PINS", {key: expected for key in distribution.ARCHIVE_PINS}), \
                patch.object(transfer, "download_archive", side_effect=download):
            yield calls

    def assert_clean(self) -> None:
        self.assertEqual(list(self.output.glob(".pueue-install-*")), [])

    def assert_installed(self, role: str) -> None:
        program = self.output / role
        metadata = program.lstat()
        self.assertTrue(stat.S_ISREG(metadata.st_mode))
        self.assertEqual(metadata.st_mode & 0o777, 0o755)
        self.assertEqual(metadata.st_size, len(PAYLOADS[role]))
        # These source-authored stand-ins use shell builtins only. run owns the
        # direct child's Wait, including timeout cleanup; no descendant exists.
        result = subprocess.run(
            [str(program), "--version"], env={}, cwd=self.root,
            capture_output=True, check=True, timeout=5,
        )
        self.assertEqual(result.stdout, f"{role} 4.0.4\n".encode())
        self.assertEqual(result.stderr, b"")

    def existing(self) -> None:
        self.output.mkdir()
        for role in distribution.PAIR:
            (self.output / role).write_bytes(b"previous " + role.encode())
