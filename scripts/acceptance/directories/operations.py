"""Single directory-token owner and identity-pinned filesystem primitives."""

from __future__ import annotations

if __name__ != "scripts.acceptance.directories.operations":
    raise ImportError("Import shared owners through scripts.acceptance")

import ctypes
import os
import secrets
import stat
import sys
import time
from collections.abc import Generator, Sequence
from contextlib import contextmanager
from dataclasses import dataclass, field
from scripts.acceptance.descriptors import close_owned, closing_owned
from scripts.acceptance.directories.ancestry import require_creation_order, retained_children
from scripts.acceptance.directories.policy import require
from pathlib import Path


_DIRECTORY_OPEN_FLAGS = os.O_RDONLY | getattr(os, "O_DIRECTORY", 0) | getattr(os, "O_CLOEXEC", 0)


_DIRECTORY_OPEN_FLAGS |= getattr(os, "O_NOFOLLOW", 0)


DIRECTORY_CREATION_PREFIX = ".delegate-create-"
_DIRECTORY_CREATION_NONCE_BYTES = 16


def _require_fd_cleanup_support():
    required = (os.open, os.stat, os.unlink, os.rmdir, os.rename, os.mkdir)
    if not all(operation in os.supports_dir_fd for operation in required):
        raise RuntimeError("identity-pinned directory cleanup is unsupported on this platform")
    if not hasattr(os, "O_DIRECTORY") or not hasattr(os, "O_NOFOLLOW"):
        raise RuntimeError("identity-pinned directory cleanup lacks O_DIRECTORY/O_NOFOLLOW")
    if os.stat not in os.supports_follow_symlinks:
        raise RuntimeError("identity-pinned directory cleanup lacks no-follow stat")


def _open_parent_directory(parent):
    _require_fd_cleanup_support()
    parent = Path(parent)
    require(parent.is_absolute(), "owned directory parent must be absolute: " + str(parent))
    try:
        descriptor = os.open(parent, _DIRECTORY_OPEN_FLAGS)
    except OSError as error:
        raise RuntimeError("cannot hold owned directory parent: " + str(parent)) from error
    try:
        identity = os.fstat(descriptor)
        require(stat.S_ISDIR(identity.st_mode), "owned directory parent is unsafe: " + str(parent))
        path_identity = os.stat(parent, follow_symlinks=False)
        require((path_identity.st_dev, path_identity.st_ino) ==
                (identity.st_dev, identity.st_ino),
                "owned directory parent changed while opening: " + str(parent))
        return descriptor, (identity.st_dev, identity.st_ino)
    except BaseException as primary:
        close_owned(descriptor, primary=primary)
        raise


def _directory_name(directory, parent):
    directory = Path(directory)
    parent = Path(parent)
    require(directory.parent == parent,
            "owned directory does not have the expected parent: " + str(directory))
    require(directory.name not in ("", ".", ".."),
            "owned directory name is invalid: " + str(directory))
    return directory.name


@dataclass(slots=True)
class OwnedDirectory:
    """Single-use authority with live pins for its directory and parent."""

    label: str
    directory: Path
    parent: Path
    identity: tuple[int, int]
    parent_identity: tuple[int, int]
    _parent_fd: int = field(repr=False)
    _directory_fd: int = field(default=-1, repr=False)
    _consumed: bool = field(default=False, init=False, repr=False)
    _staged_as: str | None = field(default=None, repr=False)
    _empty_only: bool = field(default=False, init=False, repr=False)
    _ancestor: OwnedDirectory | None = field(default=None, init=False, repr=False, compare=False)

    def _restrict_ancestors(self) -> None:
        """A failed descendant never grants authority to clear its containing tree."""
        current: OwnedDirectory | None = self
        while current is not None:
            current._empty_only = True
            current = current._ancestor

    @property
    def _recursive(self) -> bool:
        return self._staged_as is None and not self._empty_only

    @property
    def parent_fd(self) -> int:
        require(not self._consumed,
                "owned directory authority was already consumed: " + str(self.directory))
        return self._parent_fd

    @property
    def directory_fd(self) -> int:
        require(not self._consumed,
                "owned directory authority was already consumed: " + str(self.directory))
        require(self._directory_fd >= 0,
                "owned directory authority has no pinned directory: " + str(self.directory))
        return self._directory_fd

    @property
    def consumed(self) -> bool:
        """Report whether this authority was already consumed, without touching descriptors."""
        return self._consumed

    def assert_live(self) -> None:
        """Require the original directory to retain its owned pathname."""
        _validate_entry_parent(self)
        name = _directory_name(self.directory, self.parent)
        visible = os.stat(name, dir_fd=self.parent_fd, follow_symlinks=False)
        require(stat.S_ISDIR(visible.st_mode)
                and (visible.st_dev, visible.st_ino) == self.identity,
                "owned directory was replaced: " + str(self.directory))

    def _require_child_creation(self) -> None:
        self.assert_live()
        require(self._recursive, "unproven directory cannot accept a child")

    @contextmanager
    def _consuming(self) -> Generator[None, None, None]:
        try:
            yield
            self.consume()
        except BaseException as primary:
            if self._ancestor is not None:
                # A separate owner may settle this tree after the child refusal.
                self._ancestor._restrict_ancestors()
            if not self._consumed:
                self.consume(primary=primary)
            raise

    def consume(self, *, primary: BaseException | None = None) -> None:
        require(not self._consumed,
                "owned directory authority was already consumed: " + str(self.directory))
        parent_fd = self._parent_fd
        directory_fd = self._directory_fd
        self._parent_fd = -1
        self._directory_fd = -1
        self._consumed = True
        close_owned(directory_fd, parent_fd, primary=primary)


def _capture_created_directory(label, directory, parent, parent_fd, parent_identity):
    name = _directory_name(directory, parent)
    directory_fd = -1
    try:
        directory_fd = os.open(name, _DIRECTORY_OPEN_FLAGS, dir_fd=parent_fd)
        held = os.fstat(directory_fd)
        require(stat.S_ISDIR(held.st_mode) and not stat.S_ISLNK(held.st_mode),
                "owned directory is unsafe: " + str(directory))
        result = os.stat(name, dir_fd=parent_fd, follow_symlinks=False)
        require(stat.S_ISDIR(result.st_mode) and not stat.S_ISLNK(result.st_mode) and
                (result.st_dev, result.st_ino) == (held.st_dev, held.st_ino),
                "owned directory changed while being adopted: " + str(directory))
        return OwnedDirectory(str(label), Path(directory), Path(parent),
                              (held.st_dev, held.st_ino), parent_identity,
                              parent_fd, directory_fd)
    except BaseException as primary:
        close_owned(directory_fd, primary=primary)
        raise


def _rename_noreplace(source_fd, source_name, destination_fd, destination_name):
    """Publish one directory name without ever replacing an existing entry."""
    library = ctypes.CDLL(None, use_errno=True)
    source = os.fsencode(source_name)
    destination = os.fsencode(destination_name)
    if sys.platform.startswith("linux"):
        operation = getattr(library, "renameat2", None)
        if operation is None:
            raise RuntimeError("atomic no-replace rename is unavailable on this Linux runtime")
        operation.argtypes = (
            ctypes.c_int, ctypes.c_char_p, ctypes.c_int, ctypes.c_char_p, ctypes.c_uint,
        )
        operation.restype = ctypes.c_int
        result = operation(source_fd, source, destination_fd, destination, 1)
    elif sys.platform == "darwin":
        operation = getattr(library, "renameatx_np", None)
        if operation is None:
            raise RuntimeError("atomic no-replace rename is unavailable on this macOS runtime")
        operation.argtypes = (
            ctypes.c_int, ctypes.c_char_p, ctypes.c_int, ctypes.c_char_p, ctypes.c_uint,
        )
        operation.restype = ctypes.c_int
        result = operation(source_fd, source, destination_fd, destination, 0x00000004)
    else:
        raise RuntimeError("atomic no-replace rename is unsupported on this platform")
    if result != 0:
        error = ctypes.get_errno()
        raise OSError(error, os.strerror(error), str(destination_name))


def _discard_empty_creation(token: OwnedDirectory, name: str, deadline=None) -> None:
    """Retire only the pinned empty object, without walking a provisional subtree."""
    _check_cleanup_deadline(deadline)
    _validate_entry_parent(token)
    parent_fd = token.parent_fd
    descriptor = token.directory_fd
    current = os.stat(name, dir_fd=parent_fd, follow_symlinks=False)
    require((current.st_dev, current.st_ino) == token.identity,
            "directory changed before empty-only cleanup")
    require(not os.listdir(descriptor), "unproven directory contains entries")
    isolated = _isolate_directory_at(parent_fd, name, token.identity, deadline)
    _validate_entry_parent(token)
    _remove_empty_cleanup_quarantine(parent_fd, isolated, descriptor, token.identity, deadline)
    os.fsync(parent_fd)


def _validate_entry_parent(token):
    try:
        path_identity = os.stat(token.parent, follow_symlinks=False)
    except OSError as error:
        raise RuntimeError("owned directory parent is unavailable: " + str(token.parent)) from error
    require(stat.S_ISDIR(path_identity.st_mode) and not stat.S_ISLNK(path_identity.st_mode),
            "owned directory parent is unsafe: " + str(token.parent))
    require((path_identity.st_dev, path_identity.st_ino) == token.parent_identity,
            "owned directory parent was replaced: " + str(token.parent))
    held_identity = os.fstat(token.parent_fd)
    require(stat.S_ISDIR(held_identity.st_mode) and
            (held_identity.st_dev, held_identity.st_ino) == token.parent_identity,
            "held owned directory parent changed: " + str(token.parent))
    held_directory = os.fstat(token.directory_fd)
    require(stat.S_ISDIR(held_directory.st_mode) and not stat.S_ISLNK(held_directory.st_mode)
            and (held_directory.st_dev, held_directory.st_ino) == token.identity,
            "held owned directory changed: " + str(token.directory))


def _create_cleanup_quarantine(parent_fd):
    for _attempt in range(16):
        name = ".delegate-cleanup-" + secrets.token_hex(16)
        try:
            os.mkdir(name, mode=0o700, dir_fd=parent_fd)
        except FileExistsError:
            continue
        descriptor = os.open(name, _DIRECTORY_OPEN_FLAGS, dir_fd=parent_fd)
        try:
            identity = os.fstat(descriptor)
            require(stat.S_ISDIR(identity.st_mode), "cleanup quarantine is unsafe: " + name)
            return name, descriptor, (identity.st_dev, identity.st_ino)
        except BaseException as primary:
            close_owned(descriptor, primary=primary)
            raise
    raise RuntimeError("could not allocate a unique cleanup quarantine")


def _check_cleanup_deadline(deadline):
    if deadline is not None and time.monotonic() >= deadline:
        raise RuntimeError("acceptance cleanup deadline expired")


def _remove_empty_cleanup_quarantine(parent_fd, name, descriptor, expected_identity,
                                     deadline=None):
    _check_cleanup_deadline(deadline)
    require(not os.listdir(descriptor), "cleanup quarantine is not empty: " + name)
    current = os.stat(name, dir_fd=parent_fd, follow_symlinks=False)
    require(stat.S_ISDIR(current.st_mode) and not stat.S_ISLNK(current.st_mode) and
            (current.st_dev, current.st_ino) == expected_identity,
            "cleanup quarantine was replaced: " + name)
    os.rmdir(name, dir_fd=parent_fd)


def _grant_owner_access(descriptor, expected_identity, retained, deadline):
    """Grant missing owner bits only through a held descriptor of the exact owned directory.

    Replacements, non-directories, and other users' directories are refused unmodified.
    """
    held = os.fstat(descriptor)
    require(stat.S_ISDIR(held.st_mode) and (held.st_dev, held.st_ino) == expected_identity,
            "owned entry was replaced during cleanup; retained " + retained)
    if held.st_mode & stat.S_IRWXU == stat.S_IRWXU:
        return
    require(held.st_uid == os.getuid(),
            "sealed owned directory is not owned by the current user; retained " + retained)
    _check_cleanup_deadline(deadline)
    os.fchmod(descriptor, stat.S_IMODE(held.st_mode) | stat.S_IRWXU)


def _hold_owned_directory(parent_fd, name, expected_identity, deadline):
    """Open one exact owned directory by name and grant owner access before isolation."""
    _check_cleanup_deadline(deadline)
    descriptor = os.open(name, _DIRECTORY_OPEN_FLAGS, dir_fd=parent_fd)
    try:
        _grant_owner_access(descriptor, expected_identity, "in place: " + name, deadline)
        return descriptor
    except BaseException as primary:
        close_owned(descriptor, primary=primary)
        raise


def _isolate_directory_at(parent_fd, name, expected_identity, deadline=None):
    """Rename one held directory to a fresh sibling without ever replacing an entry.

    Some kernels (macOS xnu-11417) require owner write on the directory itself even
    for a same-parent rename, so the caller grants it through its held descriptor.
    """
    for _attempt in range(16):
        _check_cleanup_deadline(deadline)
        isolated_name = ".delegate-cleanup-" + secrets.token_hex(16)
        try:
            _rename_noreplace(parent_fd, name, parent_fd, isolated_name)
        except FileExistsError:
            continue
        except PermissionError as error:
            try:
                current = os.stat(name, dir_fd=parent_fd, follow_symlinks=False)
            except OSError as observation:
                raise RuntimeError("cannot verify owned directory after rename refusal (" +
                                   str(error) + "): " + name) from observation
            if (current.st_dev, current.st_ino) != expected_identity:
                raise RuntimeError("owned entry was replaced during cleanup; retained in place: " +
                                   name) from error
            raise
        return isolated_name
    raise RuntimeError("could not allocate a unique cleanup quarantine")


def _remove_directory_at(parent_fd, name, expected_identity, deadline=None):
    """Hold one exact directory, isolate it beside itself, then delete its contents.

    The granted descriptor stays open through isolation and every later identity check.
    """
    descriptor = _hold_owned_directory(parent_fd, name, expected_identity, deadline)
    with closing_owned(descriptor):
        isolated_name = _isolate_directory_at(parent_fd, name, expected_identity, deadline)
        isolated = os.stat(isolated_name, dir_fd=parent_fd, follow_symlinks=False)
        require((isolated.st_dev, isolated.st_ino) == expected_identity,
                "owned entry was replaced during cleanup; retained in quarantine: " +
                isolated_name)
        _grant_owner_access(descriptor, expected_identity, "in quarantine: " + isolated_name,
                            deadline)
        for child in os.listdir(descriptor):
            _check_cleanup_deadline(deadline)
            child_result = os.stat(child, dir_fd=descriptor, follow_symlinks=False)
            _remove_entry_at(descriptor, child,
                             (child_result.st_dev, child_result.st_ino),
                             deadline=deadline)
        _check_cleanup_deadline(deadline)
        current = os.stat(isolated_name, dir_fd=parent_fd, follow_symlinks=False)
        require((current.st_dev, current.st_ino) == expected_identity,
                "owned directory changed during cleanup: " + name)
        os.rmdir(isolated_name, dir_fd=parent_fd)


def _remove_entry_at(parent_fd, name, expected_identity, require_directory=False,
                     deadline=None, *, _allow_fifo=False):
    """Atomically isolate one exact entry before deleting any of its bytes."""
    _check_cleanup_deadline(deadline)
    visible = os.stat(name, dir_fd=parent_fd, follow_symlinks=False)
    if stat.S_ISDIR(visible.st_mode) and not _allow_fifo:
        _remove_directory_at(parent_fd, name, expected_identity, deadline)
        return
    quarantine_name, quarantine_fd, quarantine_identity = \
        _create_cleanup_quarantine(parent_fd)
    moved = False
    try:
        _check_cleanup_deadline(deadline)
        os.rename(name, "entry", src_dir_fd=parent_fd, dst_dir_fd=quarantine_fd)
        moved = True
        result = os.stat("entry", dir_fd=quarantine_fd, follow_symlinks=False)
        identity = (result.st_dev, result.st_ino)
        require(identity == expected_identity,
                "owned entry was replaced during cleanup; retained in quarantine: " +
                quarantine_name)
        is_directory = stat.S_ISDIR(result.st_mode) and not stat.S_ISLNK(result.st_mode)
        if require_directory:
            require(is_directory, "owned directory is unsafe: " + name)
        if _allow_fifo:
            require(stat.S_ISFIFO(result.st_mode) and result.st_uid == os.getuid(),
                    "owned FIFO is unsafe: " + name)
        else:
            require(stat.S_ISREG(result.st_mode) or stat.S_ISLNK(result.st_mode),
                    "unsupported unsafe entry in owned directory: " + name)
        current = os.stat("entry", dir_fd=quarantine_fd, follow_symlinks=False)
        require((current.st_dev, current.st_ino) == expected_identity,
                "owned directory entry changed during cleanup: " + name)
        os.unlink("entry", dir_fd=quarantine_fd)
        _remove_empty_cleanup_quarantine(
            parent_fd, quarantine_name, quarantine_fd, quarantine_identity,
            deadline=deadline)
    except BaseException as primary:
        if not moved:
            try:
                _remove_empty_cleanup_quarantine(
                    parent_fd, quarantine_name, quarantine_fd, quarantine_identity)
            except BaseException as cleanup:
                primary.add_note(f"quarantine cleanup failed: {cleanup}")
        close_owned(quarantine_fd, primary=primary)
        raise
    close_owned(quarantine_fd)


def remove_exact_owned_fifo(parent_fd, entry_fd, name, expected_identity,
                            expected_parent_identity, deadline=None):
    """Remove one explicitly token-owned FIFO through the shared quarantine owner."""
    require(type(parent_fd) is int and parent_fd >= 0,
            "owned FIFO parent descriptor is invalid")
    require(type(entry_fd) is int and entry_fd >= 0,
            "owned FIFO entry descriptor is invalid")
    require(isinstance(name, str) and name not in ("", ".", "..")
            and Path(name).name == name and Path(name).parent == Path("."),
            "owned FIFO entry name is invalid")
    require(isinstance(expected_identity, tuple) and len(expected_identity) == 2
            and all(type(value) is int and value >= 0 for value in expected_identity),
            "owned FIFO identity is invalid")
    require(isinstance(expected_parent_identity, tuple) and len(expected_parent_identity) == 2
            and all(type(value) is int and value >= 0 for value in expected_parent_identity),
            "owned FIFO parent identity is invalid")
    _check_cleanup_deadline(deadline)
    try:
        held_parent = os.fstat(parent_fd)
    except OSError as error:
        raise RuntimeError("owned FIFO parent descriptor is not live") from error
    require(stat.S_ISDIR(held_parent.st_mode)
            and (held_parent.st_dev, held_parent.st_ino) == expected_parent_identity,
            "owned FIFO parent descriptor was replaced")
    try:
        held_entry = os.fstat(entry_fd)
    except OSError as error:
        raise RuntimeError("owned FIFO entry descriptor is not live") from error
    require(stat.S_ISFIFO(held_entry.st_mode) and held_entry.st_uid == os.getuid()
            and (held_entry.st_dev, held_entry.st_ino) == expected_identity,
            "owned FIFO entry descriptor was replaced")
    current = os.stat(name, dir_fd=parent_fd, follow_symlinks=False)
    require(stat.S_ISFIFO(current.st_mode) and current.st_uid == os.getuid()
            and (current.st_dev, current.st_ino) == expected_identity,
            "owned FIFO was replaced: " + name)
    _remove_entry_at(
        parent_fd, name, expected_identity, deadline=deadline, _allow_fifo=True,
    )
    return True


def remove_owned_directory(token: OwnedDirectory, deadline=None) -> bool:
    """Remove one token-owned directory through its held parent descriptor."""
    require(isinstance(token, OwnedDirectory), "owned directory identity token is required")
    parent_fd = token.parent_fd
    with token._consuming():
        _check_cleanup_deadline(deadline)
        _validate_entry_parent(token)
        name = _directory_name(token.directory, token.parent)
        try:
            result = os.stat(name, dir_fd=parent_fd, follow_symlinks=False)
        except FileNotFoundError as error:
            raise RuntimeError("owned directory was replaced or removed: " +
                               str(token.directory)) from error
        require(stat.S_ISDIR(result.st_mode) and not stat.S_ISLNK(result.st_mode),
                "owned directory is unsafe: " + str(token.directory))
        require((result.st_dev, result.st_ino) == token.identity,
                "owned directory was replaced: " + str(token.directory))
        if not token._recursive:
            _discard_empty_creation(token, name, deadline)
            return True
        _remove_entry_at(parent_fd, name, token.identity, require_directory=True,
                         deadline=deadline)
        return True


def release_owned_directory(token: OwnedDirectory, deadline=None) -> bool:
    """Consume cleanup authority while deliberately retaining the directory."""
    require(isinstance(token, OwnedDirectory), "owned directory identity token is required")
    parent_fd = token.parent_fd
    with token._consuming():
        _check_cleanup_deadline(deadline)
        _validate_entry_parent(token)
        name = _directory_name(token.directory, token.parent)
        result = os.stat(name, dir_fd=parent_fd, follow_symlinks=False)
        require(stat.S_ISDIR(result.st_mode) and not stat.S_ISLNK(result.st_mode),
                "owned directory is unsafe: " + str(token.directory))
        require((result.st_dev, result.st_ino) == token.identity,
                "owned directory was replaced: " + str(token.directory))
        return True


def _report_cleanup_failures(message: str, failures: Sequence[tuple[str, Exception]]) -> None:
    """Keep individual causes, including secondary pin faults, behind the existing summary."""
    if failures:
        detail = "; ".join(text for text, _ in failures)
        raise RuntimeError(f"{message}: {detail}") from ExceptionGroup(
            message, [error for _, error in failures])


def release_owned_directories(entries) -> None:
    """Consume every token in reverse order, retaining directories; raise one aggregate."""
    failures = []
    for entry in reversed(tuple(entries)):
        try:
            release_owned_directory(entry)
        except (OSError, RuntimeError) as error:
            failures.append((entry.label + ": " + str(error), error))
    _report_cleanup_failures("directory ownership release failed", failures)


def _clear_contents(descriptor: int, directory: Path, registered: dict[Path, OwnedDirectory], deadline) -> None:
    """Keep registered children intact and clear only the unregistered parts between them."""
    keep = {}
    for name in retained_children(directory, registered):
        _check_cleanup_deadline(deadline)
        path = directory / name
        visible = os.stat(name, dir_fd=descriptor, follow_symlinks=False)
        require(stat.S_ISDIR(visible.st_mode), "retained directory is unsafe: " + str(path))
        identity = (visible.st_dev, visible.st_ino)
        child = registered.get(path)
        if child is not None:
            # Its own clear ran first. Never acquire deletion authority for its name again.
            held = os.fstat(descriptor)
            require(identity == child.identity and (held.st_dev, held.st_ino) == child.parent_identity,
                    "retained directory was replaced: " + str(path))
        else:
            connector = os.open(name, _DIRECTORY_OPEN_FLAGS, dir_fd=descriptor)
            with closing_owned(connector):
                held = os.fstat(connector)
                require((held.st_dev, held.st_ino) == identity,
                        "connecting directory was replaced: " + str(path))
                _clear_contents(connector, path, registered, deadline)
        keep[name] = identity

    for name in os.listdir(descriptor):
        if name in keep:
            continue
        _check_cleanup_deadline(deadline)
        result = os.stat(name, dir_fd=descriptor, follow_symlinks=False)
        identity = (result.st_dev, result.st_ino)
        require(identity not in keep.values(), "retained directory moved during cleanup")
        _remove_entry_at(descriptor, name, identity, deadline=deadline)
    require(set(os.listdir(descriptor)) == set(keep),
            "unexpected contents after cleanup: " + str(directory))
    for name, identity in keep.items():
        current = os.stat(name, dir_fd=descriptor, follow_symlinks=False)
        require((current.st_dev, current.st_ino) == identity,
                "retained directory changed during cleanup: " + str(directory / name))


def clear_owned_directory(token: OwnedDirectory, deadline=None, *,
                          _registered: dict[Path, OwnedDirectory] | None = None) -> bool:
    """Remove an owned directory's contents while retaining its exact root."""
    require(isinstance(token, OwnedDirectory), "owned directory identity token is required")
    parent_fd = token.parent_fd
    descriptor = token.directory_fd
    with token._consuming():
        require(token._recursive, "unproven directory cannot be cleared")
        _check_cleanup_deadline(deadline)
        _validate_entry_parent(token)
        name = _directory_name(token.directory, token.parent)
        result = os.stat(name, dir_fd=parent_fd, follow_symlinks=False)
        require(stat.S_ISDIR(result.st_mode) and not stat.S_ISLNK(result.st_mode),
                "owned directory is unsafe: " + str(token.directory))
        require((result.st_dev, result.st_ino) == token.identity,
                "owned directory was replaced: " + str(token.directory))
        _clear_contents(descriptor, token.directory, _registered or {}, deadline)
        current = os.stat(name, dir_fd=parent_fd, follow_symlinks=False)
        require((current.st_dev, current.st_ino) == token.identity,
                "owned directory changed during cleanup: " + str(token.directory))
        return True


def _transfer_child_ownership(token: OwnedDirectory,
                              parent_token: OwnedDirectory) -> bool:
    """Move one direct child's cleanup authority into its owned parent tree."""
    require(isinstance(token, OwnedDirectory) and isinstance(parent_token, OwnedDirectory),
            "owned child and parent identity tokens are required")
    require(token._recursive and parent_token._recursive, "unproven directory cannot absorb a child")
    require(token.parent == parent_token.directory and
            token.parent_identity == parent_token.identity,
            "owned child is not directly contained by the parent token")
    try:
        parent_token.assert_live()
        return release_owned_directory(token)
    except BaseException:
        # The child may have been created separately, without a link back to this parent.
        parent_token._restrict_ancestors()
        raise


class DirectoryOwner:
    """Own exact disposable directories until rollback or explicit transfer."""

    def __init__(self):
        self._entries = []
        self._transferred = False
        self._unresolved_creation = False

    def _append_created(self, label, directory, parent, parent_fd=None,
                        parent_identity=None):
        require(not self._transferred, "directory ownership was already transferred")
        directory = Path(directory)
        parent = Path(parent)
        require(all(existing.directory != directory for existing in self._entries),
                "owned directory was registered twice: " + str(directory))
        if parent_fd is None or parent_identity is None:
            parent_fd, parent_identity = _open_parent_directory(parent)
            close_after = True
        else:
            close_after = False
        try:
            entry = _capture_created_directory(label, directory, parent, parent_fd,
                                               parent_identity)
            entry._ancestor = self._owned_ancestor(directory)
            self._entries.append(entry)
            return entry
        except BaseException as primary:
            if close_after:
                close_owned(parent_fd, primary=primary)
            raise

    def _owned_ancestor(self, directory: Path) -> OwnedDirectory | None:
        return next((entry for entry in reversed(self._entries)
                     if entry.directory in directory.parents), None)

    def _restrict_registered_ancestors(self, directory: Path) -> None:
        # A supplied parent may be held separately from an outer registered root.
        for entry in self._entries:
            if entry.directory in directory.parents:
                entry._restrict_ancestors()

    def _create_one(self, label, directory, parent, mode, *, parent_token: OwnedDirectory | None = None):
        name = _directory_name(directory, parent)
        ancestor = parent_token or self._owned_ancestor(directory)
        stage = DIRECTORY_CREATION_PREFIX + secrets.token_hex(_DIRECTORY_CREATION_NONCE_BYTES)
        parent_fd, parent_identity = _open_parent_directory(parent)
        descriptor = -1
        entry = None
        try:
            if ancestor is not None:
                if ancestor.directory == parent:
                    require(parent_identity == ancestor.identity, "child creation parent changed")
                ancestor._require_child_creation()
            os.mkdir(stage, mode=mode, dir_fd=parent_fd)
            descriptor = os.open(stage, _DIRECTORY_OPEN_FLAGS, dir_fd=parent_fd)
            held = os.fstat(descriptor)
            require(stat.S_ISDIR(held.st_mode), "staged owned directory is unsafe")
            entry = OwnedDirectory(str(label), directory, parent, (held.st_dev, held.st_ino),
                                   parent_identity, parent_fd, descriptor, _staged_as=stage)
            entry._ancestor = ancestor
            self._entries.append(entry)
            visible = os.stat(stage, dir_fd=parent_fd, follow_symlinks=False)
            require((visible.st_dev, visible.st_ino) == entry.identity,
                    "staged owned directory changed before publication")
            _rename_noreplace(parent_fd, stage, parent_fd, name)
            os.fsync(parent_fd)
            entry.assert_live()
            entry._staged_as = None
            return entry
        except BaseException as primary:
            if entry is not None and self._entries and self._entries[-1] is entry:
                entry._staged_as = stage
                self._resolve_staging_failure(entry, primary)
            else:
                # No pin was acquired, so even an empty pathname is insufficient.
                try:
                    os.stat(stage, dir_fd=parent_fd, follow_symlinks=False)
                except FileNotFoundError:
                    pass
                except BaseException as observation:
                    self._unresolved_creation = True
                    primary.add_note(f"cannot verify staging directory: {observation}")
                else:
                    self._unresolved_creation = True
                    primary.add_note("unverified staging directory retained: " + stage)
                finally:
                    close_owned(descriptor, parent_fd, primary=primary)
            raise

    def _resolve_staging_failure(self, entry: OwnedDirectory, primary: BaseException) -> None:
        """A rename can take effect and still raise. Preserve publication custody until settlement."""
        try:
            stage = entry._staged_as
            if stage is None:
                raise RuntimeError("creation staging name is missing")
            try:
                visible = os.stat(stage, dir_fd=entry.parent_fd, follow_symlinks=False)
            except FileNotFoundError:
                # Settlement will verify the destination independently, including on rollback.
                return
            require((visible.st_dev, visible.st_ino) == entry.identity, "creation staging name was replaced")
            _discard_empty_creation(entry, stage)
        except BaseException as cleanup:
            self._unresolved_creation = True
            primary.add_note(f"directory staging cleanup failed: {cleanup}")
        self._entries.pop()
        try:
            entry.consume()
        except BaseException as cleanup:
            self._unresolved_creation = True
            primary.add_note(f"directory staging pin release failed: {cleanup}")

    def create(self, label, directory, parent, mode=0o700, parents=False):
        """Create and immediately own one exact directory path."""
        directory = Path(directory)
        try:
            return self._create(label, directory, Path(parent), mode, parents)
        except BaseException:
            self._restrict_registered_ancestors(directory)
            raise

    def _create(self, label, directory, parent, mode, parents, *, parent_token: OwnedDirectory | None = None):
        require(not self._transferred, "directory ownership was already transferred")
        require(all(existing.directory != directory for existing in self._entries),
                "owned directory was registered twice: " + str(directory))
        try:
            os.lstat(directory)
        except FileNotFoundError:
            pass
        else:
            raise FileExistsError("owned directory already exists: " + str(directory))

        if not parents:
            return self._create_one(label, directory, parent, mode, parent_token=parent_token)

        require(parent == directory.parent or parent in directory.parents,
                "owned directory parent is not an ancestor: " + str(parent))
        missing = []
        candidate = directory.parent
        while True:
            try:
                result = os.stat(candidate, follow_symlinks=False)
            except FileNotFoundError:
                missing.append(candidate)
                next_candidate = candidate.parent
                require(next_candidate != candidate,
                        "owned directory parent chain reached the filesystem root")
                candidate = next_candidate
                continue
            require(stat.S_ISDIR(result.st_mode) and not stat.S_ISLNK(result.st_mode),
                    "owned directory ancestor is unsafe: " + str(candidate))
            break
        for path in reversed(missing):
            path_label = str(label) + " parent"
            self._create_one(path_label, path, path.parent, mode)
        return self._create_one(label, directory, directory.parent, mode)

    def create_child(self, label: str, directory: Path, parent: OwnedDirectory) -> OwnedDirectory:
        """Constrain the parent token even when the direct child has its own owner."""
        require(directory.parent == parent.directory, "creation outside the supplied parent")
        try:
            parent._require_child_creation()
            return self._create(label, directory, parent.directory, 0o700, False, parent_token=parent)
        except BaseException:
            parent._restrict_ancestors()
            self._restrict_registered_ancestors(directory)
            raise

    def adopt_created(self, label, directory, parent):
        """Adopt a directory created immediately before this call."""
        require(not self._transferred, "directory ownership was already transferred")
        directory = Path(directory)
        parent = Path(parent)
        require(all(existing.directory != directory for existing in self._entries),
                "owned directory was registered twice: " + str(directory))
        return self._append_created(label, directory, parent)

    def transfer(self):
        require(not self._transferred, "directory ownership was already transferred")
        self._require_complete()
        self._transferred = True
        entries = tuple(self._entries)
        self._entries.clear()
        return entries

    def transfer_child_to(self, parent_token: OwnedDirectory) -> bool:
        """Transfer one direct child into an already owned recursive tree."""
        require(not self._transferred, "directory ownership was already transferred")
        require(len(self._entries) == 1,
                "child ownership transfer requires exactly one directory")
        self._require_complete()
        _transfer_child_ownership(self._entries[0], parent_token)
        self._entries.clear()
        self._transferred = True
        return True

    def _require_complete(self) -> None:
        require(not any(entry.consumed for entry in self._entries),
                "directory ownership was already consumed")
        require(not self._unresolved_creation and all(entry._recursive for entry in self._entries),
                "directory publication was not verified")
        require_creation_order(entry.directory for entry in self._entries)

    def release(self) -> bool:
        """Retain owned directories while consuming this owner's authorities."""
        require(not self._transferred, "directory ownership was already transferred")
        try:
            release_owned_directories(tuple(self._entries))
            require(not self._unresolved_creation, "creation cleanup remains unverified")
        finally:
            # A handled aggregate consumed every token; an interruption keeps the live ones.
            self._entries[:] = [entry for entry in self._entries if not entry.consumed]
            self._transferred = not self._entries
        return True

    def clear(self) -> bool:
        """Delete owned contents while retaining each exact directory root."""
        require(not self._transferred, "transferred directory ownership cannot be cleared")
        self._require_complete()
        registered = {entry.directory: entry for entry in self._entries}
        failures = []
        for entry in reversed(self._entries):
            try:
                clear_owned_directory(entry, _registered=registered)
            except (OSError, RuntimeError) as error:
                self._restrict_registered_ancestors(entry.directory)
                failures.append((entry.label + ": " + str(error), error))
        self._entries.clear()
        self._transferred = True
        _report_cleanup_failures("directory ownership clear failed", failures)
        return True

    def rollback(self):
        require(not self._transferred, "transferred directory ownership cannot roll back")
        # On failure release() must still distinguish spent pins from live ones.
        # Access to a spent token fails before any descriptor can be closed twice.
        rollback_owned_directories(tuple(self._entries))
        require(not self._unresolved_creation, "creation cleanup remains unverified")
        self._entries.clear()
        return True


def _is_ancestor_entry(ancestor: OwnedDirectory, descendant: OwnedDirectory) -> bool:
    return ancestor.directory != descendant.directory and ancestor.directory in descendant.directory.parents


def _retain_after_descendant_failure(entry: OwnedDirectory, failures, deadline=None):
    """Consume an ancestor token without deleting its quarantined descendant."""
    try:
        if deadline is None:
            release_owned_directory(entry)
        else:
            release_owned_directory(entry, deadline=deadline)
    except (OSError, RuntimeError) as error:
        failures.append((entry.label + ": ancestor retained after descendant cleanup failure: " +
                         str(error), error))


def rollback_owned_directories(entries, deadline=None):
    """Roll back transferred exact-directory ownership in reverse order."""
    entries = tuple(entries)
    require_creation_order(entry.directory for entry in entries if isinstance(entry, OwnedDirectory))
    failures = []
    failed_entries = []
    for entry in reversed(entries):
        try:
            require(isinstance(entry, OwnedDirectory),
                    "directory rollback ownership entry is invalid")
            if any(_is_ancestor_entry(entry, failed) for failed in failed_entries):
                _retain_after_descendant_failure(entry, failures, deadline)
                continue
            if deadline is None:
                remove_owned_directory(entry)
            else:
                remove_owned_directory(entry, deadline=deadline)
        except (OSError, RuntimeError) as error:
            label = entry.label if isinstance(entry, OwnedDirectory) else "invalid"
            if isinstance(entry, OwnedDirectory) and not entry._recursive:
                failures.append((label + ": cleanup of unverified publication failed", error))
            else:
                failures.append((label + ": " + str(error), error))
            if isinstance(entry, OwnedDirectory):
                failed_entries.append(entry)
    _report_cleanup_failures("directory rollback failed", failures)
    return True
