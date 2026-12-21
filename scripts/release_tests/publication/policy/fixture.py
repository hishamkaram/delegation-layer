"""Exact distribution and observed destination examples."""

from __future__ import annotations

import unittest

from scripts.acceptance.evidence.digests import sha
from scripts.release_verification.candidate.inventory import MANIFEST_PATH
from scripts.release_verification.candidate.manifest import ArtifactEntry
from scripts.release_verification.candidate.manifest import BuildInputs
from scripts.release_verification.candidate.locator import CandidateLocator
from scripts.release_verification.candidate.manifest import CandidateManifest
from scripts.release_verification.candidate.manifest import SourceIdentity
from scripts.release_verification.candidate.manifest import Toolchains
from scripts.release_verification.candidate.encoding import encode_manifest
from scripts.release_verification.candidate.inventory import expected_inventory
from scripts.release_verification.candidate.inventory import npm_package_path
from scripts.release_verification.publication.contract import ReleaseSubject
from scripts.release_verification.publication.release import ObservedRelease
from scripts.release_verification.publication.release import ReleaseAsset
from scripts.release_verification.publication.body import release_body
from scripts.acceptance.evidence.source import VerificationError


VERSION = "0.1.37"


TAG = "v" + VERSION


BUILD = "a1" * 20


MERGED = BUILD


BASE = "c3" * 20


TREE = "b2" * 20


TGZ = npm_package_path(VERSION)


FORMULA = "delegation-layer.rb"


def payload_files(**overrides: bytes) -> dict[str, bytes]:
    """Distinct bytes for each of the seven inventory files."""
    files = {path: f"{path} candidate bytes\n".encode() for path, *_ in expected_inventory(VERSION)}
    files.update(overrides)
    return files


def manifest_for(files: dict[str, bytes]) -> CandidateManifest:
    inputs = BuildInputs(goreleaser_config_sha256="1" * 64,
                         go_sum_sha256="2" * 64,
                         toolchains=Toolchains(go="1.27.3", goreleaser="2.18.1", python="3.12.13",
                                               node="22.11.0"))
    artifacts = tuple(ArtifactEntry(path=path, kind=kind, os=os_name, arch=arch, size=len(files[path]),
                                    sha256=sha(files[path]))
                      for path, kind, os_name, arch in expected_inventory(VERSION))
    return CandidateManifest(version=VERSION, build_tag=TAG,
                             source=SourceIdentity(commit=BUILD, tree=TREE, base_commit=BASE),
                             build=inputs, artifacts=artifacts)


def promotion_for(files: dict[str, bytes] | None = None) -> ReleaseSubject:
    manifest = manifest_for(payload_files() if files is None else files)
    locator = CandidateLocator(repository="owner/delegation-layer", run_id=39714439980, run_attempt=2,
                               artifact_id=12399736217, artifact_archive_sha256="9" * 64,
                               manifest_sha256=sha(encode_manifest(manifest)))
    return ReleaseSubject(locator=locator, manifest=manifest)


def release(*names: str, draft: bool = True, digests: dict[str, str] | None = None,
            tag: str = TAG, target: str = MERGED, prerelease: bool = False,
            body: str | None = None) -> ObservedRelease:
    files = payload_files()
    expected = {name: sha(data) for name, data in files.items()}
    expected[MANIFEST_PATH] = sha(encode_manifest(manifest_for(files)))
    expected.update(digests or {})
    return ObservedRelease(tag=tag, target_commit=target, draft=draft, prerelease=prerelease,
                           assets=tuple(ReleaseAsset(name=name, sha256=expected[name]) for name in names),
                           body=release_body(promotion_for(files)) if body is None else body)


class ContractCase(unittest.TestCase):
    def assertCode(self, code, function, *args, **kwargs):
        with self.assertRaises(VerificationError) as caught:
            function(*args, **kwargs)
        self.assertEqual(caught.exception.code, code)
