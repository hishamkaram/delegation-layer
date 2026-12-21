"""VCS identity and dirty build rejection."""

from pathlib import Path
import sys
import unittest

if __package__ in (None, ""):
    sys.path.insert(0, str(Path(__file__).resolve().parents[3]))

from scripts.release_verification.candidate_build import stamps
from scripts.release_tests.candidate_build.examples import COMMIT, refused


class VcsStampTests(unittest.TestCase):
    def stamp(self, revision=COMMIT, modified="false"):
        return (f"x: go1.27.3\n\tpath\texample.invalid/delegate\n\tbuild\tvcs=git\n"
                f"\tbuild\tvcs.revision={revision}\n\tbuild\tvcs.time=2026-01-01T00:00:00Z\n"
                f"\tbuild\tvcs.modified={modified}\n").encode()

    def test_stamp_must_name_the_built_commit_unmodified(self):
        stamps.require_vcs_identity(self.stamp(), COMMIT)
        refused(self, "go_vcs_revision_mismatch", stamps.require_vcs_identity, self.stamp("d4" * 20), COMMIT)
        refused(self, "go_vcs_modified", stamps.require_vcs_identity, self.stamp(modified="true"), COMMIT)

    def test_missing_or_duplicated_stamp_is_refused(self):
        bare = b"x: go1.27.3\n\tbuild\t-buildvcs=false\n"
        refused(self, "go_vcs_revision_mismatch", stamps.require_vcs_identity, bare, COMMIT)
        refused(self, "go_vcs_stamp_invalid", stamps.require_vcs_identity,
                self.stamp() + b"\tbuild\tvcs.revision=" + COMMIT.encode() + b"\n", COMMIT)
        refused(self, "go_vcs_modified", stamps.require_vcs_identity,
                self.stamp().replace(b"\tbuild\tvcs.modified=false\n", b""), COMMIT)


if __name__ == "__main__":
    unittest.main()
