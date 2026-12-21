"""Proof file publication and interrupt boundaries."""

from __future__ import annotations

import errno
import os
from pathlib import Path
import sys
import unittest
from unittest import mock

repository_root = str(Path(__file__).resolve().parents[3])
if repository_root not in sys.path:
    sys.path.insert(0, repository_root)

from scripts.release_verification.candidate_install import export as output_proof
from scripts.release_verification import filesystem as filesystem
from scripts.release_tests.candidate_install.checkout import ProofCase


class ExportTests(ProofCase):
    def test_export_reads_back_the_exact_new_bytes(self) -> None:
        path = self.tree.root / "proof.json"
        self.assertEqual(output_proof.export_file(path, b'{"proof":1}\n'), b'{"proof":1}\n')
        self.assertEqual(os.stat(path).st_mode & 0o777, 0o600)

    def test_an_existing_target_refuses_and_keeps_its_bytes(self) -> None:
        path = self.tree.root / "proof.json"
        path.write_bytes(b"prior")
        self.assertRefused("candidate_install_evidence_unwritable", output_proof.export_file, path, b"new")
        self.assertEqual(path.read_bytes(), b"prior")

    def test_a_write_fault_is_reported_not_swallowed(self) -> None:
        path = self.tree.root / "proof.json"
        with mock.patch.object(filesystem, "write_all", side_effect=OSError(28, "no space")):
            self.assertRefused("candidate_install_evidence_write_failed", output_proof.export_file, path, b"data")

    def test_an_interrupted_write_closes_once_keeps_the_interrupt_and_reads_nothing_back(self) -> None:
        path, interrupt, created, closes = self.tree.root / "proof.json", KeyboardInterrupt(), [], []
        real_create, real_close = filesystem.create_new_file, os.close

        def create(target, code, *, stage):
            created.append(real_create(target, code, stage=stage))
            return created[-1]

        def close(descriptor):
            if descriptor in created:
                closes.append(descriptor)
            real_close(descriptor)

        with mock.patch.object(filesystem, "create_new_file", side_effect=create), \
                mock.patch.object(filesystem.os, "close", side_effect=close), \
                mock.patch.object(filesystem, "write_all", side_effect=interrupt), \
                mock.patch.object(output_proof, "read_bounded_regular_file") as readback, \
                self.assertRaises(KeyboardInterrupt) as caught:
            output_proof.export_file(path, b"data")
        self.assertIs(caught.exception, interrupt)
        self.assertEqual((len(closes), readback.call_count), (1, 0))
        with self.assertRaises(OSError) as closed:
            os.fstat(closes[0])
        self.assertEqual(closed.exception.errno, errno.EBADF)


if __name__ == "__main__":
    unittest.main()
