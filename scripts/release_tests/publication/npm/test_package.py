"""Bind local TGZ input before mutation."""

from __future__ import annotations

import os
from pathlib import Path
import sys
import unittest

if __package__ in (None, ""):
    sys.path.insert(0, str(Path(__file__).resolve().parents[4]))

from scripts.release_verification.candidate.inventory import MANIFEST_PATH
from scripts.release_tests.publication.npm.fixture import TGZ, VERSIONS, NpmDeliveryCase


class LocalPackageTests(NpmDeliveryCase):
    def test_tampered_package_refuses_before_any_child(self):
        (self.payload / TGZ).write_bytes(b"tampered")
        self.refused("candidate_npm_package_digest_mismatch")
        self.assertEqual((self.calls, self.receipt["commands"]), ([], []))

    def test_package_changed_after_observation_refuses_before_publish(self):
        def replace(path: Path) -> None:
            path.unlink()
            os.symlink(self.payload / MANIFEST_PATH, path)

        changes = {"rewritten": lambda path: path.write_bytes(self.data + b"x"), "symlinked": replace,
                   "same size": lambda path: path.write_bytes(bytes(len(self.data)))}
        for label, change in changes.items():
            with self.subTest(change=label):
                self.reset()

                def before(name: str, change=change) -> None:
                    if name == VERSIONS:
                        change(self.payload / TGZ)

                self.refused("candidate_npm_package_changed", before=before)
                # The npm latest guard reads before the payload recheck, which still precedes any publish.
                self.assertEqual(self.keys(), ["versions", "latest"])


if __name__ == "__main__":
    unittest.main()
