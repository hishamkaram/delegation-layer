"""Extract the exact executable set into an invocation-owned directory."""

from __future__ import annotations

from pathlib import Path
from pathlib import PurePosixPath
import shutil
import tarfile

from scripts.acceptance.directories.operations import DirectoryOwner
from scripts.release_verification.installation import BINARIES
from scripts.release_verification.installation import MAX_BINARY
from scripts.acceptance.evidence.source import VerificationError
from scripts.release_verification.receipt import remember_directory


def extract_archive(archive: Path, target: Path, owner: DirectoryOwner, receipt: dict) -> None:
    token = owner.create("release extraction", target, target.parent)
    remember_directory(receipt, token)
    receipt["artifact"]["extraction_path"] = str(target.resolve())
    found = set()
    try:
        with tarfile.open(archive, "r|gz") as bundle:
            for count, member in enumerate(bundle, 1):
                parts = PurePosixPath(member.name).parts
                if (count > 256 or len(member.name) > 4096 or member.size < 0
                        or member.size > MAX_BINARY or member.name.startswith("/")
                        or "\\" in member.name or ".." in parts):
                    raise VerificationError("archive_member_invalid", "extract-archive")
                if member.name in BINARIES:
                    if not member.isfile() or member.name in found:
                        raise VerificationError("archive_member_invalid", "extract-archive")
                    source = bundle.extractfile(member)
                    if source is None:
                        raise VerificationError("archive_member_invalid", "extract-archive")
                    with source, (target / member.name).open("xb") as output:
                        shutil.copyfileobj(source, output, 1024 * 1024)
                    (target / member.name).chmod(member.mode & 0o777)
                    found.add(member.name)
                elif not member.isdir() and not (member.isfile() and len(parts) == 1):
                    raise VerificationError("archive_member_invalid", "extract-archive")
    except (OSError, tarfile.TarError):
        raise VerificationError("archive_invalid", "extract-archive") from None
    if found != set(BINARIES):
        raise VerificationError("release_binary_missing", "extract-archive")
