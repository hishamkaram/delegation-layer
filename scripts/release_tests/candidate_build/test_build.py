"""Successful development candidate builds."""

from pathlib import Path
import sys
import unittest

if __package__ in (None, ""):
    sys.path.insert(0, str(Path(__file__).resolve().parents[3]))

from scripts.release_tests.candidate_build.fixtures import FixtureCase
from scripts.acceptance.evidence.digests import sha
from scripts.release_verification.candidate.inventory import ArtifactKind
from scripts.release_verification.candidate.encoding import parse_manifest
from scripts.release_tests.candidate_build.expected import DECOY_CREDENTIAL, DECOY_VARIABLES, PAYLOAD_NAMES


COMMAND_NAMES = [
    "git-toplevel", "git-head", "git-tree", "git-status", "git-base-commit", "git-base-ancestor",
    "git-clone", "git-checkout", "git-head", "git-tree", "git-status", "git-origin", "git-tag",
    "go-version", "go-env-goroot", "goreleaser-version", "python-version", "node-version",
    "fetch-pueue", "goreleaser-release", "npm-pack", "render-formula", *(["go-version-m"] * 8),
]


class SuccessTests(FixtureCase):
    def test_builds_the_exact_payload_manifest_and_receipt(self):
        before = self.source_snapshot()
        result = self.build(environment=self.fixture.environment(**DECOY_VARIABLES))
        self.assertEqual((result.exit_code, result.output), (0, ""))
        payload = self.scratch / "payload"
        self.assertEqual(sorted(path.name for path in payload.iterdir()), PAYLOAD_NAMES)
        manifest = parse_manifest((payload / "candidate-manifest.json").read_bytes())
        self.assertEqual((manifest.version, manifest.build_tag), ("0.1.37", "v0.1.37"))
        self.assertEqual((manifest.source.commit, manifest.source.tree, manifest.source.base_commit),
                         (self.fixture.head, self.fixture.tree, self.fixture.base))
        toolchains = manifest.build.toolchains
        self.assertEqual((toolchains.go, toolchains.goreleaser, toolchains.node), ("1.27.3", "2.18.1", "22.11.0"))
        self.assertRegex(toolchains.python, r"^\d+\.\d+\.\d+$")
        for entry in manifest.artifacts:
            data = (payload / entry.path).read_bytes()
            self.assertEqual((entry.size, entry.sha256), (len(data), sha(data)), entry.path)
        self.assertEqual(manifest.build.go_sum_sha256,
                         sha((self.fixture.repository / "go.sum").read_bytes()))
        self.assertEqual(manifest.build.goreleaser_config_sha256,
                         sha((self.fixture.repository / ".goreleaser.yaml").read_bytes()))
        self.assertFalse((self.scratch / "work").exists())
        self.assertEqual(self.source_snapshot(), before)
        self.assertEqual(before[1], "")

    def test_receipt_records_commands_without_remote_or_publication_actions(self):
        self.assertEqual(self.build().exit_code, 0)
        receipt = self.receipt()
        self.assertEqual((receipt["verdict"], receipt["stage"], receipt["failure"]), ("pass", "complete", None))
        self.assertEqual([record["name"] for record in receipt["commands"]], COMMAND_NAMES)
        self.assertTrue(all(record["exit_code"] == 0 for record in receipt["commands"]))
        argv = {record["name"]: record["argv"] for record in receipt["commands"]}
        self.assertEqual(argv["goreleaser-release"][1:], ["release", "--clean", "--skip=publish"])
        self.assertEqual(argv["fetch-pueue"], ["bash", "scripts/fetch-pueue-assets.sh", ".release/pueue"])
        self.assertEqual(argv["git-tag"][:2], ["git", "tag"])
        self.assertEqual(argv["git-tag"][2:], ["v0.1.37", self.fixture.head])
        flat = [word for record in receipt["commands"] for word in record["argv"]]
        for forbidden in ("push", "--snapshot", "--skip=validate", "gh", "attestation", "-buildvcs=false"):
            self.assertNotIn(forbidden, flat)
        self.assertEqual(receipt["manifest_sha256"],
                         sha((self.scratch / "payload" / "candidate-manifest.json").read_bytes()))

    def test_build_children_never_see_credentials_or_build_flag_overrides(self):
        result = self.build(environment=self.fixture.environment(**DECOY_VARIABLES))
        self.assertEqual(result.exit_code, 0, result.output)
        names = self.fixture.tool_environment_names()
        self.assertTrue(names)
        self.assertFalse(names & set(DECOY_VARIABLES), names & set(DECOY_VARIABLES))
        self.assertIn("GOTOOLCHAIN", names)
        self.assertNotIn(DECOY_CREDENTIAL, (self.scratch / "receipt.json").read_text())

    def test_formula_is_the_canonical_renderer_output_of_the_built_checksums(self):
        self.assertEqual(self.build().exit_code, 0)
        payload = self.scratch / "payload"
        rendered = self.fixture.render(self.case, "v0.1.37", payload / "checksums.txt")
        self.assertEqual((payload / "delegation-layer.rb").read_bytes(), rendered)
        manifest = parse_manifest((payload / "candidate-manifest.json").read_bytes())
        for entry in manifest.artifacts:
            if entry.kind is ArtifactKind.ARCHIVE:
                self.assertIn(f'url "https://github.com/hishamkaram/delegation-layer/releases/download/'
                              f'v0.1.37/{entry.path}"', rendered.decode())
                self.assertIn(f'sha256 "{entry.sha256}"', rendered.decode())

    def test_identical_inputs_build_identical_candidates(self):
        self.assertEqual(self.build().exit_code, 0)
        second = self.scratch / "second"
        second.mkdir()
        again = self.run_builder(*self.fixture.build_arguments(second))
        self.assertEqual(again.exit_code, 0, again.output)
        for name in PAYLOAD_NAMES:
            self.assertEqual((self.scratch / "payload" / name).read_bytes(),
                             (second / "payload" / name).read_bytes(), name)


if __name__ == "__main__":
    unittest.main()
