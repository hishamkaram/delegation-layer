"""Native proof binds direct lifetime sources and all gate scripts, including tests."""

import hashlib
from pathlib import Path
import tempfile
import unittest
from unittest.mock import patch

from scripts.acceptance.native_lifetime import fingerprint
from scripts.acceptance.processes.control.contracts import BoundedCommandResult


class FingerprintTests(unittest.TestCase):
    def setUp(self) -> None:
        self.root = Path(self.enterContext(tempfile.TemporaryDirectory())).resolve()
        self.lifetime = self.root / "internal/lifetime"
        self.gate = self.root / "scripts/acceptance/native_lifetime"
        self.package_sources = (
            self.lifetime / "first.go",
            self.lifetime / "internal/darwinmarker/marker_darwin.go",
        )
        self.gate_sources = tuple(self.gate / name for name in (
            "__init__.py", "cli.py", "contract.py", "fingerprint.py", "receipt.py",
            "tests/__init__.py", "tests/test_fingerprint.py", "tests/test_proof.py",
            "tests/test_receipt.py", "tests/nested/fixture.py",
        ))
        for path in (*self.package_sources, *self.gate_sources):
            path.parent.mkdir(parents=True, exist_ok=True)
            path.write_text(path.relative_to(self.root).as_posix(), encoding="utf-8")
        self.enterContext(patch.object(
            fingerprint, "run_bounded_command", return_value=BoundedCommandResult(0, b"a" * 40)))

    def test_each_native_and_gate_input_is_framed_exactly_once(self) -> None:
        def expected(paths):
            names = [path.relative_to(self.root).as_posix().encode("utf-8") for path in sorted(paths)]
            return hashlib.sha256(b"".join(name + b"\0" + name for name in names)).hexdigest()

        self.assertEqual(fingerprint.source_fingerprint(self.root), (
            "a" * 40, expected(self.package_sources), expected(self.gate_sources)))

    def test_source_fingerprint_includes_extracted_contract_and_native_files(self) -> None:
        first = fingerprint.source_fingerprint(self.root)
        contract = self.gate / "contract.py"
        contract.write_text("changed pure receipt validation", encoding="utf-8")
        changed_gate = fingerprint.source_fingerprint(self.root)
        self.assertEqual(first[:2], changed_gate[:2])
        self.assertNotEqual(first[2], changed_gate[2])
        self.package_sources[1].write_text("changed Darwin backend", encoding="utf-8")
        changed_package = fingerprint.source_fingerprint(self.root)
        self.assertEqual(changed_gate[0], changed_package[0])
        self.assertNotEqual(changed_gate[1], changed_package[1])
        self.assertEqual(changed_gate[2], changed_package[2])

    def test_reader_test_changes_affect_only_the_gate_digest(self) -> None:
        original = fingerprint.source_fingerprint(self.root)
        source = self.gate / "tests/test_receipt.py"
        source.write_text("changed the proof reader exercises", encoding="utf-8")
        current = fingerprint.source_fingerprint(self.root)
        self.assertEqual(original[:2], current[:2])
        self.assertNotEqual(original[2], current[2])

    def test_missing_gate_seed_is_never_hashed_as_a_complete_proof(self) -> None:
        (self.gate / "tests/test_receipt.py").unlink()
        with self.assertRaises(RuntimeError):
            fingerprint.source_fingerprint(self.root)

    def test_gate_byte_limit_applies_across_files(self) -> None:
        size = sum(path.stat().st_size for path in self.gate_sources)
        with patch.object(fingerprint, "MAX_SOURCE_BYTES", size):
            fingerprint.source_fingerprint(self.root)
        with patch.object(fingerprint, "MAX_SOURCE_BYTES", size - 1), self.assertRaisesRegex(RuntimeError, "proof bound"):
            fingerprint.source_fingerprint(self.root)

    def test_oversized_source_is_rejected_before_unbounded_read(self) -> None:
        source = self.package_sources[1]
        with source.open("wb") as stream:
            stream.truncate(fingerprint.MAX_SOURCE_BYTES + 1)
        native = Path.read_bytes

        def refuse_unbounded(path):
            if path == source:
                self.fail("the proof allocated an over-budget source before checking the bound")
            return native(path)

        with patch.object(Path, "read_bytes", refuse_unbounded), self.assertRaisesRegex(RuntimeError, "proof bound"):
            fingerprint.source_fingerprint(self.root)

    def test_replaced_source_symlink_does_not_authorize_other_bytes(self) -> None:
        for path in (self.gate / "receipt.py", self.package_sources[0]):
            with self.subTest(path=path.name):
                original = path.with_suffix(".saved")
                path.rename(original)
                path.symlink_to(original)
                try:
                    with self.assertRaises(RuntimeError):
                        fingerprint.source_fingerprint(self.root)
                finally:
                    path.unlink()
                    original.rename(path)
