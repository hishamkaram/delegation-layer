"""Require the exact container bytes and fresh destination paths."""

from dataclasses import replace
from pathlib import Path
import sys
import unittest

if __package__ in (None, ""):
    sys.path.insert(0, str(Path(__file__).resolve().parents[3]))

from scripts.release_tests.candidate.identity import OTHER_COMMIT
from scripts.release_tests.candidate.hosted import DOWNLOAD, FULL_SEQUENCE
from scripts.release_tests.candidate.fixtures import CandidateArtifactCase
from scripts.release_tests.candidate.distribution import manifest_bytes, payload_files
from scripts.release_tests.candidate.changes import BEFORE_DOWNLOAD, setting, resized


class ContainerBindingTests(CandidateArtifactCase):
    def test_container_bytes_must_equal_metadata_and_locator_and_stay_retained(self):
        served = self.serve(change=resized(1))
        self.refused("candidate_container_mismatch", served.locator)
        self.assertEqual(self.requested(), FULL_SEQUENCE)
        container = self.root / f"load-{self.loads}" / "container.zip"
        self.assertEqual(container.read_bytes(), served.container.read_bytes())
        self.assertEqual(self.payload_names(), [])

    def test_a_container_larger_than_its_metadata_keeps_the_transport_error(self):
        served = self.serve(change=resized(-1))
        self.refused("command_output_exceeded", served.locator)
        self.assertEqual(self.requested(), FULL_SEQUENCE)
        self.assertTrue((self.root / f"load-{self.loads}" / "container.zip").exists())

    def test_a_locator_digest_the_metadata_also_claims_must_match_the_downloaded_bytes(self):
        lie = "0" * 64
        served = self.serve(change=setting("artifact", "digest", "sha256:" + lie))
        self.refused("candidate_container_mismatch", replace(served.locator, artifact_archive_sha256=lie))
        self.assertEqual(self.payload_names(), [])

    def test_foreign_manifest_or_source_commit_is_refused_before_any_payload_write(self):
        files = payload_files()

        def other_head(replies):
            replies["artifact"]["workflow_run"]["head_sha"] = OTHER_COMMIT
            replies["attempt"]["head_sha"] = OTHER_COMMIT
        foreign = self.serve(files=files, manifest=manifest_bytes(files), change=other_head)
        self.refused("candidate_source_mismatch", foreign.locator)
        self.assertEqual(self.requested()[-1], DOWNLOAD)
        self.assertEqual(self.payload_names(), [])


class DestinationTests(CandidateArtifactCase):
    def test_existing_container_is_never_overwritten(self):
        served = self.serve()
        container, payload = self.destinations()
        container.write_bytes(b"keep")
        self.refused("github_download_destination_invalid", served.locator, container=container,
                     payload=payload)
        self.assertEqual(container.read_bytes(), b"keep")
        self.assertEqual(self.requested(), BEFORE_DOWNLOAD)

    def test_payload_must_be_an_empty_directory_apart_from_the_container(self):
        served = self.serve()
        container, payload = self.destinations()
        (payload / "checksums.txt").write_bytes(b"keep")
        self.refused("candidate_payload_directory_invalid", served.locator, container=container,
                     payload=payload)
        self.assertEqual((payload / "checksums.txt").read_bytes(), b"keep")
        link = payload.parent / "linked-payload"
        link.symlink_to(payload)
        for target, destination in ((payload.parent / "missing", container), (link, container),
                                    (payload, payload / "container.zip")):
            (payload / "checksums.txt").unlink(missing_ok=True)
            with self.subTest(payload=target.name, container=destination.name):
                self.refused("candidate_payload_directory_invalid", served.locator,
                             container=destination, payload=target)
        self.assertEqual(self.requested(), [])


if __name__ == "__main__":
    unittest.main()
