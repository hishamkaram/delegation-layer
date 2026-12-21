"""Bind the native proof to its revision, lifetime Go sources and Python gate."""

import hashlib
from itertools import islice
import os
from pathlib import Path
import re

from scripts.acceptance.evidence.bounded_files import BoundedReadError, ReadFailure, read_bounded_regular_file
from scripts.acceptance.processes.control.run import run_bounded_command


MAX_SOURCE_BYTES = 32 * 1024 * 1024
MAX_SOURCE_FILES = 256
_GATE_SEEDS = frozenset({
    "__init__.py", "cli.py", "contract.py", "fingerprint.py", "receipt.py",
    "tests/__init__.py", "tests/test_fingerprint.py", "tests/test_proof.py", "tests/test_receipt.py",
})


def _source_digest(root: Path, directory: Path, pattern: str, label: str,
                   required: frozenset[str] = frozenset()) -> str:
    files = sorted(islice(directory.rglob(pattern), MAX_SOURCE_FILES + 1))
    if not files or len(files) > MAX_SOURCE_FILES:
        raise RuntimeError(f"{label} source file count is outside the proof bound")
    if required.difference(path.relative_to(directory).as_posix() for path in files):
        raise RuntimeError(f"{label} is missing a required source file")
    remaining = MAX_SOURCE_BYTES
    digest = hashlib.sha256()
    for path in files:
        try:
            content = read_bounded_regular_file(path, remaining)
        except BoundedReadError as error:
            if error.reason is ReadFailure.TOO_LARGE:
                raise RuntimeError(f"{label} source exceeds the proof bound") from error
            raise RuntimeError(f"{label} source is not a readable regular file") from error
        remaining -= len(content)
        digest.update(path.relative_to(root).as_posix().encode("utf-8"))
        digest.update(b"\0")
        digest.update(content)
    return digest.hexdigest()


def source_fingerprint(root: Path) -> tuple[str, str, str]:
    revision_result = run_bounded_command(
        ["git", "rev-parse", "--verify", "HEAD"], dict(os.environ),
        cwd=root, capture=True, max_output=64 * 1024,
    )
    if revision_result.exit_code != 0:
        raise RuntimeError("git could not resolve the native proof source revision")
    revision = revision_result.output.decode("utf-8").strip()
    if re.fullmatch(r"[0-9a-fA-F]{40}|[0-9a-fA-F]{64}", revision) is None:
        raise RuntimeError("git returned an invalid source revision")
    package_hash = _source_digest(root, root / "internal/lifetime", "*.go", "lifetime package")
    gate_hash = _source_digest(root, root / "scripts/acceptance/native_lifetime", "*.py",
                               "native lifetime gate", _GATE_SEEDS)
    return revision.lower(), package_hash, gate_hash
