"""Source fingerprints for release gate selection."""
from pathlib import Path
from scripts.acceptance.evidence.source import fingerprint_sources
from scripts.acceptance.native_evidence.source_contract import NATIVE_SOURCE_SEEDS


RELEASE_ENTRY = NATIVE_SOURCE_SEEDS[0]
SOURCE_FILES = {"archive-smoke": (".github/workflows/release.yml",), "native-acceptance": NATIVE_SOURCE_SEEDS[1:]}



def source_seeds(kind: str) -> tuple[str, ...]:
    return (RELEASE_ENTRY, *SOURCE_FILES[kind])


def source_fingerprint(kind: str) -> dict[str, object]:
    return fingerprint_sources(Path(__file__).resolve().parents[2], source_seeds(kind))
