"""ZIP fixture members, forward-only writes and read-size observation."""

from __future__ import annotations

from collections.abc import Buffer
from dataclasses import dataclass
import io
from pathlib import Path
import zipfile

from scripts.release_verification.candidate.inventory import MANIFEST_PATH


MIB = 1024 * 1024


class _ForwardOnly(io.BufferedIOBase):
    """A non-seekable sink, so ZipFile writes data descriptors as the producer does."""

    def __init__(self, raw: io.BufferedWriter):
        super().__init__()
        self._raw = raw

    def write(self, data: Buffer) -> int:
        return self._raw.write(data)

    def writable(self) -> bool:
        return True

    def tell(self) -> int:
        return self._raw.tell()

    def flush(self) -> None:
        self._raw.flush()


@dataclass(frozen=True)
class Member:
    """One ZIP member to write, with the header fields a test may vary."""

    name: str
    data: bytes
    compression: int = zipfile.ZIP_DEFLATED
    external_attr: int = 0o100644 << 16
    comment: bytes = b""


def members(files: dict[str, bytes], manifest: bytes, **compression: int) -> list[Member]:
    """The flat payload members in the producer's sorted order."""
    entries = {**files, MANIFEST_PATH: manifest}
    return [Member(name, entries[name], compression.get(name, zipfile.ZIP_DEFLATED))
            for name in sorted(entries)]


def write_zip(path: Path, entries: list[Member], *, comment: bytes = b"", central=None) -> bytes:
    """Write a real streamed ZIP; ``central`` may alter central-directory records before close."""
    with path.open("xb") as raw, _ForwardOnly(raw) as writer, zipfile.ZipFile(writer, "w") as bundle:
        bundle.comment = comment
        for entry in entries:
            info = zipfile.ZipInfo(entry.name, date_time=(2026, 1, 1, 0, 0, 0))
            info.compress_type, info.external_attr, info.comment = (
                entry.compression, entry.external_attr, entry.comment)
            with bundle.open(info, "w") as member:
                for start in range(0, len(entry.data), MIB):
                    member.write(entry.data[start:start + MIB])
        if central is not None:
            central(bundle.infolist())
    return path.read_bytes()


class ReadSpy:
    """The container file as the loader opened it, recording every forwarded read size."""

    def __init__(self, raw: io.BufferedReader, reads: list[int]):
        self._raw, self._reads = raw, reads

    def read(self, size: int = -1) -> bytes:
        self._reads.append(size)
        return self._raw.read(size)

    def __getattr__(self, name: str):
        return getattr(self._raw, name)

    def __enter__(self) -> ReadSpy:
        return self

    def __exit__(self, *exc_info: object) -> None:
        self._raw.close()
