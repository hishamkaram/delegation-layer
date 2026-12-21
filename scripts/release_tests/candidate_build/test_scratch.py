"""Build receipts must reflect the actual state after failed scratch creation."""

import json
import os
from pathlib import Path
import sys
import tempfile
import unittest
from unittest.mock import patch

from scripts.acceptance.evidence.source import VerificationError
from scripts.acceptance.testing.resources import open_descriptors
from scripts.release_tests.candidate_build.fixtures import VERSION
from scripts.release_verification.candidate_build.build import build_candidate
from scripts.release_verification.candidate_build.paths import BuildPaths
from scripts.release_verification.candidate_build.plan import BuildRequest


class ScratchPublicationTests(unittest.TestCase):
    def test_parent_sync_refusal_never_reports_retained_scratch_as_removed(self):
        request = BuildRequest(version=VERSION, commit="a" * 40, base_commit="b" * 40,
                               repository="hishamkaram/delegation-layer")
        for state in ("empty", "populated", "replaced"):
            with self.subTest(state=state), tempfile.TemporaryDirectory() as temporary:
                root = Path(temporary).resolve()
                paths = BuildPaths(root / "source", root / "work", root / "payload",
                                   root / "receipt.json", root / "goreleaser", sys.executable)
                paths.source_root.mkdir()
                sentinel = paths.work_dir / "unclaimed"
                native_sync = os.fsync
                refused = False

                def refuse_once(fd):
                    nonlocal refused
                    if not refused and paths.work_dir.is_dir() and os.path.samestat(os.fstat(fd), root.stat()):
                        refused = True
                        if state == "replaced":
                            paths.work_dir.rename(root / "displaced")
                            paths.work_dir.mkdir()
                        if state != "empty":
                            sentinel.write_text("untouched")
                        raise OSError("directory sync refused")
                    native_sync(fd)

                before = open_descriptors()
                with patch.object(os, "fsync", side_effect=refuse_once), \
                        patch("subprocess.Popen", side_effect=AssertionError("child launched")) as launch, \
                        self.assertRaises(VerificationError) as caught:
                    build_candidate(request, paths, {"HOME": str(root), "PATH": "/usr/bin:/bin"})
                launch.assert_not_called()
                self.assertTrue(refused)
                self.assertEqual(caught.exception.code, "build_directory_unavailable")
                self.assertEqual(open_descriptors(), before)
                receipt = json.loads(paths.receipt_path.read_text())
                self.assertEqual(receipt["failure"]["code"], "build_directory_unavailable")
                cleanup = receipt["cleanup"]
                if state != "empty":
                    self.assertEqual(sentinel.read_text(), "untouched")
                    self.assertEqual(cleanup["dispositions"]["scratch"], "failed")
                    self.assertEqual(cleanup["status"], "failed")
                    self.assertTrue(cleanup["errors"])
                    self.assertNotIn(str(root), json.dumps(cleanup))
                    self.assertNotIn(str(root), str(caught.exception.__notes__))
                    if state == "replaced":
                        self.assertTrue((root / "displaced").is_dir())
                else:
                    self.assertFalse(paths.work_dir.exists())
                    self.assertEqual(cleanup["dispositions"]["scratch"], "removed")
                    self.assertEqual(cleanup["status"], "settled")
