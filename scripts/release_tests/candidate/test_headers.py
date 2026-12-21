"""Reject malformed ZIP central directory entries."""

from collections.abc import Callable
import io
from pathlib import Path
import struct
import sys
import unittest
import zipfile

if __package__ in (None, ""):
    sys.path.insert(0, str(Path(__file__).resolve().parents[3]))

from scripts.release_verification.candidate.inventory import MANIFEST_PATH
from scripts.release_verification.candidate.encoding import parse_manifest
from scripts.release_tests.candidate.fixtures import CandidateArtifactCase
from scripts.release_tests.candidate.hosted import Served
from scripts.release_tests.candidate.members import FORMULA


def _central_offset(data: bytes, start: int, name: str) -> int:
    offset, encoded = start, name.encode("ascii")
    while data[offset:offset + 4] == b"PK\x01\x02":
        name_length, extra_length, comment_length = struct.unpack_from("<3H", data, offset + 28)
        if data[offset + 46:offset + 46 + name_length] == encoded:
            return offset
        offset += 46 + name_length + extra_length + comment_length
    raise AssertionError(f"no central record for {name}")


def invalid_utf8_name(data: bytes, name: str, *, central: bool, flag: bool = True) -> bytes:
    """Make one header's copy of ``name`` invalid UTF-8, optionally flagged as UTF-8 (bit 11)."""
    with zipfile.ZipFile(io.BytesIO(data)) as bundle:
        local = bundle.getinfo(name).header_offset
        offset = _central_offset(data, bundle.start_dir, name) if central else local
    flags_at, name_at = (offset + 8, offset + 46) if central else (offset + 6, offset + 30)
    patched = bytearray(data)
    if flag:
        flags = int.from_bytes(patched[flags_at:flags_at + 2], "little") | 0x800
        patched[flags_at:flags_at + 2] = flags.to_bytes(2, "little")
    patched[name_at] = 0xFF
    return bytes(patched)


def central_change(name: str, change: Callable[[zipfile.ZipInfo], None]):
    """A ``central`` hook that alters one member's central record only; its local header is unchanged."""
    def apply(infos: list[zipfile.ZipInfo]) -> None:
        change(next(info for info in infos if info.filename == name))
    return apply


def patched_data(info: zipfile.ZipInfo) -> None:
    info.flag_bits |= 0x20


def unsupported_version(info: zipfile.ZipInfo) -> None:
    info.extract_version = zipfile.MAX_EXTRACT_VERSION + 1


class MalformedHeaderTests(CandidateArtifactCase):
    """Header faults the standard reader raises as UnicodeDecodeError or NotImplementedError.

    Each case first loads the same unaltered producer ZIP, then serves the altered
    bytes with a digest recomputed into the metadata and the locator.
    """

    def setUp(self):
        super().setUp()
        self.valid = self.serve()
        self.load(self.valid.locator)
        self.copy_order = [MANIFEST_PATH, *(entry.path for entry in
                                            parse_manifest(self.valid.manifest).artifacts)]

    def assert_invalid(self, served: Served, cause: type[BaseException]) -> None:
        error = self.refused("candidate_zip_invalid", served.locator)
        self.assertEqual(error.stage, "load-candidate-artifact")
        self.assertIs(type(error.__cause__), cause)

    def assert_partial(self, failing: str) -> None:
        """Every member copied before ``failing`` is kept whole; ``failing`` exists empty."""
        index = self.copy_order.index(failing)
        self.assertEqual(self.payload_names(), sorted(self.copy_order[:index + 1]))
        payload = self.root / f"load-{self.loads}" / "payload"
        for name in self.copy_order[:index]:
            expected = self.valid.manifest if name == MANIFEST_PATH else self.valid.files[name]
            self.assertEqual((payload / name).read_bytes(), expected, name)
        self.assertEqual((payload / failing).stat().st_size, 0)

    def altered(self, data: bytes) -> Served:
        return self.replace_container(self.valid, data)

    def test_an_invalid_utf8_central_name_is_refused_before_any_write(self):
        data = self.valid.container.read_bytes()
        self.assert_invalid(self.altered(invalid_utf8_name(data, FORMULA, central=True)), UnicodeDecodeError)
        self.assertEqual(self.payload_names(), [])

    def test_an_invalid_utf8_local_name_is_refused_and_earlier_files_are_kept(self):
        failing = self.copy_order[2]
        data = self.valid.container.read_bytes()
        self.assert_invalid(self.altered(invalid_utf8_name(data, failing, central=False)), UnicodeDecodeError)
        self.assert_partial(failing)

    def test_the_same_local_name_bytes_without_the_utf8_flag_stay_a_name_mismatch(self):
        failing = self.copy_order[2]
        data = invalid_utf8_name(self.valid.container.read_bytes(), failing, central=False, flag=False)
        self.assert_invalid(self.altered(data), zipfile.BadZipFile)
        self.assert_partial(failing)

    def test_a_central_extract_version_above_the_reader_is_refused_before_any_write(self):
        self.assert_invalid(self.serve(central=central_change(FORMULA, unsupported_version)),
                            NotImplementedError)
        self.assertEqual(self.payload_names(), [])

    def test_central_patched_data_on_the_manifest_is_refused_before_any_write(self):
        self.assert_invalid(self.serve(central=central_change(MANIFEST_PATH, patched_data)),
                            NotImplementedError)
        self.assertEqual(self.payload_names(), [])

    def test_central_patched_data_on_a_later_member_keeps_earlier_files(self):
        failing = self.copy_order[2]
        self.assert_invalid(self.serve(central=central_change(failing, patched_data)), NotImplementedError)
        self.assert_partial(failing)


if __name__ == "__main__":
    unittest.main()
