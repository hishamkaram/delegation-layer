"""Pin output and staging identities through verified pair publication and cleanup."""

from __future__ import annotations

from collections.abc import Generator
from contextlib import contextmanager
from dataclasses import dataclass
import gzip
import os
from pathlib import Path
import secrets
import stat
from typing import IO, Literal

from scripts.pueue_assets import distribution, transfer
from scripts.pueue_assets.bounded import copy_bounded
from scripts.pueue_assets.distribution import InstallError
from scripts.pueue_assets.integrity import verify_archive
from scripts.pueue_assets.members import copy_member, validate_members


DIRECTORY_FLAGS = os.O_RDONLY | os.O_DIRECTORY | os.O_NOFOLLOW | os.O_CLOEXEC


@dataclass(frozen=True)
class Destination:
    requested: Path
    fd: int
    lineage: tuple[tuple[int, str, int], ...]

    def check(self) -> None:
        for parent, name, child in self.lineage:
            named = os.stat(name, dir_fd=parent, follow_symlinks=False)
            held = os.fstat(child)
            if not stat.S_ISDIR(named.st_mode) or not os.path.samestat(named, held):
                raise InstallError("output directory identity changed")
        named = self.requested.lstat()
        if not stat.S_ISDIR(named.st_mode) or not os.path.samestat(named, os.fstat(self.fd)):
            raise InstallError("requested output directory identity changed")
        for role in distribution.PAIR:
            try:
                target = os.stat(role, dir_fd=self.fd, follow_symlinks=False)
            except FileNotFoundError:
                continue
            if not stat.S_ISREG(target.st_mode):
                raise InstallError(f"output {role} must be a regular file, not a symlink or special file")


@contextmanager
def destination(path: Path) -> Generator[Destination, None, None]:
    requested = path if path.is_absolute() else Path.cwd() / path
    if requested.is_symlink():
        raise InstallError("output directory must not be a symlink")
    # Native resolution supports legitimate parent aliases, e.g. macOS /var.
    canonical = requested.resolve(strict=False)
    descriptors = [os.open(canonical.anchor, DIRECTORY_FLAGS)]
    lineage: list[tuple[int, str, int]] = []
    operation_error: BaseException | None = None
    try:
        for name in canonical.parts[1:]:
            parent = descriptors[-1]
            try:
                os.mkdir(name, 0o755, dir_fd=parent)
            except FileExistsError:
                pass  # Opening with O_DIRECTORY/O_NOFOLLOW validates the existing component.
            child = os.open(name, DIRECTORY_FLAGS, dir_fd=parent)
            descriptors.append(child)
            lineage.append((parent, name, child))
        result = Destination(requested, descriptors[-1], tuple(lineage))
        result.check()
        yield result
    except BaseException as error:
        operation_error = error
        raise
    finally:
        faults: list[BaseException] = []
        for descriptor in reversed(descriptors):
            try:
                os.close(descriptor)
            except BaseException as error:
                faults.append(error)
        if faults:
            cleanup_error = BaseExceptionGroup("destination descriptor close faults", faults)
            if operation_error is not None:
                raise BaseExceptionGroup("installation and destination cleanup failed", [operation_error, cleanup_error])
            raise cleanup_error


def remove_staging(output: Destination, name: str, stage: int | None, identity: os.stat_result | None) -> None:
    faults: list[OSError] = []
    if stage is not None:
        try:
            if identity is None or not os.path.samestat(identity, os.fstat(stage)):
                raise OSError("staging handle identity changed")
            entries = os.listdir(stage)
        except OSError as error:
            entries = []
            faults.append(error)
        for entry in entries:
            try:
                os.unlink(entry, dir_fd=stage)
            except OSError as error:
                faults.append(error)
        try:
            os.close(stage)
        except OSError as error:
            faults.append(error)
    try:
        named = os.stat(name, dir_fd=output.fd, follow_symlinks=False)
        if identity is None or not stat.S_ISDIR(named.st_mode) or not os.path.samestat(identity, named):
            raise OSError("staging directory identity changed; replacement retained")
        os.rmdir(name, dir_fd=output.fd)
    except OSError as error:
        faults.append(error)
    if faults:
        detail = "; ".join(str(error) for error in faults)
        raise InstallError(f"could not clean staging {output.requested / name}: {detail}") from ExceptionGroup("staging cleanup faults", faults)


@contextmanager
def staging(output: Destination) -> Generator[int, None, None]:
    name = ".pueue-install-" + secrets.token_hex(12)
    os.mkdir(name, 0o700, dir_fd=output.fd)
    stage: int | None = None
    identity: os.stat_result | None = None
    operation_error: BaseException | None = None
    try:
        identity = os.stat(name, dir_fd=output.fd, follow_symlinks=False)
        stage = os.open(name, DIRECTORY_FLAGS, dir_fd=output.fd)
        actual = os.fstat(stage)
        if not os.path.samestat(identity, actual):
            raise InstallError("staging directory identity changed during open")
        identity = actual
        yield stage
    except BaseException as error:
        # This resource owner must also unwind interruption; nothing is swallowed.
        operation_error = error
        raise
    finally:
        try:
            remove_staging(output, name, stage, identity)
        except InstallError as error:
            if operation_error is not None:
                raise BaseExceptionGroup("installation and staging cleanup failed", [operation_error, error]) from error
            raise


@contextmanager
def stage_file(stage: int, name: str, mode: Literal["rb", "wb"]) -> Generator[IO[bytes], None, None]:
    flags = os.O_NOFOLLOW | os.O_CLOEXEC
    flags |= os.O_WRONLY | os.O_CREAT | os.O_EXCL if mode == "wb" else os.O_RDONLY
    descriptor = os.open(name, flags, 0o600, dir_fd=stage)
    with os.fdopen(descriptor, mode) as handle:
        yield handle


def stage_pair(stage: int) -> None:
    # Bound decompression before tar metadata parsing, including extension headers.
    # This remains an archive container; unselected executable members are never extracted.
    with stage_file(stage, "distribution.tar.gz", "rb") as compressed:
        with gzip.GzipFile(fileobj=compressed) as source, stage_file(stage, "distribution.tar", "wb") as target:
            copy_bounded(source, target, distribution.MAX_TAR)
    with stage_file(stage, "distribution.tar", "rb") as container:
        selected = validate_members(container)
        for role in distribution.PAIR:
            with stage_file(stage, role, "wb") as target:
                copy_member(container, target, selected[role])
                os.fchmod(target.fileno(), 0o755)


def install_pair(output_path: Path, system: str, architecture: str) -> None:
    key = (system, architecture)
    archive_name = distribution.archive_name(system, architecture)
    with destination(output_path) as output, staging(output) as stage:
        with stage_file(stage, "distribution.tar.gz", "wb") as target:
            transfer.download_archive(f"{distribution.RELEASE_URL}/{archive_name}", target)
        verify_archive(stage_file(stage, "distribution.tar.gz", "rb"), distribution.ARCHIVE_PINS[key])
        stage_pair(stage)
        output.check()
        try:
            for role in distribution.PAIR:
                os.replace(role, role, src_dir_fd=stage, dst_dir_fd=output.fd)
        except OSError as error:
            raise InstallError(f"could not publish Pueue pair; installation may be partial: {error}") from error
        output.check()
