"""Independent byte budgets and candidate size fixtures."""

from dataclasses import replace
from pathlib import Path
import unittest

from scripts.release_tests.candidate.examples import manifest
from scripts.release_verification.candidate.inventory import ArtifactKind
from scripts.acceptance.evidence.source import VerificationError


MIB = 1024 * 1024


KIB = 1024


KIND_LIMITS = {
    ArtifactKind.ARCHIVE: 256 * MIB, ArtifactKind.NPM_PACKAGE: 16 * MIB,
    ArtifactKind.CHECKSUMS: 64 * KIB, ArtifactKind.HOMEBREW_FORMULA: 64 * KIB,
}


VERSION = "0.1.37"


def sized(kind: ArtifactKind, size: int):
    """The canonical manifest with every entry of ``kind`` set to ``size`` bytes."""
    value = manifest()
    return replace(value, artifacts=tuple(
        replace(entry, size=size) if entry.kind is kind else entry for entry in value.artifacts))


def sparse(path: Path, size: int) -> Path:
    """A file of ``size`` bytes that occupies no data blocks."""
    with path.open("xb") as handle:
        handle.truncate(size)
    return path


def refused_code(test: unittest.TestCase, function, *arguments, **keywords) -> VerificationError:
    with test.assertRaises(VerificationError) as caught:
        function(*arguments, **keywords)
    return caught.exception
