"""Require the bound local payload before publishing."""

from __future__ import annotations

import os
from pathlib import Path
import sys
import unittest

if __package__ in (None, ""):
    sys.path.insert(0, str(Path(__file__).resolve().parents[4]))

from scripts.release_verification.publication.github import prepare_release_assets
from scripts.release_verification.candidate.inventory import MANIFEST_PATH
from scripts.release_tests.candidate.distribution import manifest_bytes, payload_files
from scripts.release_tests.publication.github.fixture import PAYLOAD_DIRECTORY, DeliveryCase, artifact, promotion
from scripts.release_tests.publication.github.requests import NAMES, CREATE, GENERATE, UPLOAD


class LocalPayloadTests(DeliveryCase):
    def test_changed_extra_or_symlinked_payload_refuses_before_any_request(self):
        name = NAMES[0]
        original = (self.payload / name).read_bytes()
        (self.payload / name).write_bytes(original + b"!")
        self.refused("candidate_delivery_payload_mismatch", self.prepare)
        (self.payload / name).write_bytes(original[:-1] + b"!")
        self.refused("candidate_delivery_payload_mismatch", self.prepare)
        copy = self.tree.root / "copy"
        copy.write_bytes(original)
        (self.payload / name).unlink()
        (self.payload / name).symlink_to(copy)
        self.refused("candidate_delivery_payload_mismatch", self.prepare)
        (self.payload / name).unlink()
        (self.payload / name).write_bytes(original)
        (self.payload / "extra").write_bytes(b"x")
        self.refused("candidate_delivery_payload_inventory_mismatch", self.prepare)
        (self.payload / "extra").unlink()
        (self.payload / MANIFEST_PATH).unlink()
        self.refused("candidate_delivery_payload_inventory_mismatch", self.prepare)
        self.assertEqual(self.log(), [])

    def test_bytes_changed_between_uploads_stop_before_the_next_upload(self):
        def change_next(count: int) -> None:
            if count == 1:
                with (self.payload / NAMES[1]).open("ab") as sink:
                    sink.write(b"!")

        self.refused("candidate_delivery_payload_mismatch", self.prepare, before_upload=change_next)
        self.assertEqual(self.mutations(), [GENERATE, CREATE, UPLOAD])

    def test_noncanonical_overlapping_or_foreign_directories_refuse_before_any_request(self):
        link = self.tree.root / "linked"
        link.symlink_to(self.payload.parent, target_is_directory=True)
        self.refused("candidate_delivery_path_invalid", self.prepare, payload=link / PAYLOAD_DIRECTORY)
        self.refused("candidate_delivery_path_invalid", self.prepare,
                     payload=self.payload / ".." / PAYLOAD_DIRECTORY)
        self.refused("candidate_delivery_path_invalid", self.prepare,
                     payload=Path(os.path.relpath(self.payload)))
        self.refused("candidate_delivery_path_invalid", self.prepare, bodies=self.tree.root / "missing")
        self.refused("candidate_delivery_directories_overlap", self.prepare, bodies=self.payload.parent)
        changed = payload_files(**{NAMES[-1]: b"other bytes\n"})
        other = promotion(changed, manifest_bytes(changed))
        self.refused("candidate_delivery_artifact_mismatch", prepare_release_assets, self.promotion,
                     artifact(other, self.payload), client=self.client(), ports=self.ports(),
                     work_directory=self.bodies)
        self.assertEqual(self.log(), [])


if __name__ == "__main__":
    unittest.main()
