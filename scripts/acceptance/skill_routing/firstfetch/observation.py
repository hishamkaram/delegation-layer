"""Measure native plugin files during a bounded first-fetch observation window."""

from collections.abc import Mapping
from dataclasses import dataclass
import hashlib
import json
import os
from pathlib import Path
import stat
from typing import Literal

from scripts.acceptance.evidence.bounded_files import BoundedReadError, read_bounded_regular_file
from scripts.acceptance.skill_routing import plugin_startup
from scripts.acceptance.skill_routing.firstfetch.identity import first_fetch_plugin
from scripts.acceptance.skill_routing.firstfetch.inventory import unique_inventory_object


MAX_FIRST_FETCH_PROGRESS_BYTES = 8 * 1024 * 1024


@dataclass(frozen=True)
class _NativeFileSample:
    data: bytes
    identity: tuple[int, int, int, int]


@dataclass(frozen=True)
class _NativePluginSample:
    session: str
    plugin: Path
    prefix: bytes
    marker: _NativeFileSample
    skill: _NativeFileSample


@dataclass(frozen=True)
class _NativeObservation:
    state: Literal["pending", "invalid", "captured"]
    sample: _NativePluginSample | None = None
    reason: Literal["window_unobserved", "native_evidence_invalid", "source_changed"] | None = None


class FirstFetchObservationUnverified(ValueError):
    """The native measurement window did not establish usable file evidence."""

    def __init__(self, reason: Literal["window_unobserved", "native_evidence_invalid", "source_changed",
                                       "launch_scratch_unverified"]):
        super().__init__("native first-fetch observation unverified: " + reason)
        self.reason = reason


def _root_plugin_prefix(data: bytes) -> tuple[str, Path | None, bytes] | None:
    roots: list[tuple[dict[str, object], int]] = []
    position = 0
    for line in data.splitlines(keepends=True):
        if not line.endswith(b"\n"):
            break  # Only an incomplete trailing record is pending.
        position += len(line)
        if not line.strip():
            continue
        event = json.loads(line, object_pairs_hook=unique_inventory_object)
        if not isinstance(event, dict):
            raise ValueError("native first-fetch progress is not an object")
        if (event.get("type") == "system" and event.get("subtype") == "init" and
                event.get("parent_tool_use_id") is None):
            roots.append((event, position))
    if not roots:
        return None
    if len(roots) != 1:
        raise ValueError("native first-fetch progress has multiple root initializations")
    event, end = roots[0]
    session, plugin = first_fetch_plugin([event])
    return session, plugin, data[:end]


def _sample_native_file(root: Path, path: Path, limit: int) -> _NativeFileSample:
    if not path.is_relative_to(root) or ".." in path.relative_to(root).parts:
        raise ValueError("native first-fetch file is outside the launch scratch")
    try:
        canonical = path.resolve(strict=True)
    except RuntimeError as error:
        raise ValueError("native first-fetch file has a symlink loop") from error
    if not path.is_relative_to(root) or canonical != path:
        raise ValueError("native first-fetch file is outside the canonical launch scratch")
    directory = os.open(root, os.O_RDONLY | os.O_DIRECTORY | os.O_NOFOLLOW)
    try:
        parts = path.relative_to(root).parts
        for part in parts[:-1]:
            nested = os.open(part, os.O_RDONLY | os.O_DIRECTORY | os.O_NOFOLLOW, dir_fd=directory)
            os.close(directory)
            directory = nested
        descriptor = os.open(parts[-1], os.O_RDONLY | os.O_NOFOLLOW | os.O_NONBLOCK, dir_fd=directory)
        try:
            before = os.fstat(descriptor)
            if not stat.S_ISREG(before.st_mode) or before.st_size > limit:
                raise ValueError("native first-fetch file is nonregular or oversized")
            chunks: list[bytes] = []
            remaining = limit + 1
            while remaining:
                chunk = os.read(descriptor, remaining)
                if not chunk:
                    break
                chunks.append(chunk)
                remaining -= len(chunk)
            after = os.fstat(descriptor)
            identity = (before.st_dev, before.st_ino, before.st_size, before.st_mtime_ns)
            if (identity != (after.st_dev, after.st_ino, after.st_size, after.st_mtime_ns) or
                    sum(map(len, chunks)) != before.st_size):
                raise ValueError("native first-fetch file changed during measurement")
            return _NativeFileSample(b"".join(chunks), identity)
        finally:
            os.close(descriptor)
    finally:
        os.close(directory)


class FirstFetchObserver:
    """Own one bounded measurement during a borrowed synchronous poll callback."""

    def __init__(self, transcript: Path, scratch: Path, source_skill: Path, controls: Mapping[str, object]):
        self.transcript = transcript
        try:
            self.scratch = scratch.resolve(strict=True)
            if scratch.is_symlink() or not self.scratch.is_dir() or any(self.scratch.iterdir()):
                raise FirstFetchObservationUnverified("launch_scratch_unverified")
        except (OSError, RuntimeError) as error:
            raise FirstFetchObservationUnverified("launch_scratch_unverified") from error
        self.source_skill = source_skill
        try:
            self.source_size = source_skill.stat().st_size
        except OSError as error:
            raise FirstFetchObservationUnverified("source_changed") from error
        if self.source_size > plugin_startup.MAX_ARCHIVE_BYTES:
            raise FirstFetchObservationUnverified("source_changed")
        self.source_sha256 = controls.get("skill_sha256")
        origin = controls.get("first_fetch_origin")
        if not isinstance(origin, str):
            raise FirstFetchObservationUnverified("native_evidence_invalid")
        self.marker_size = len(plugin_startup.origin_bytes(origin))
        self.observation = _NativeObservation("pending")

    def sample(self) -> None:
        if self.observation.state != "pending":
            return
        try:
            if not self.transcript.exists() and not self.transcript.is_symlink():
                return
            data = read_bounded_regular_file(self.transcript, MAX_FIRST_FETCH_PROGRESS_BYTES)
            identity = _root_plugin_prefix(data)
            if identity is None or identity[1] is None:
                return
            session, plugin, prefix = identity
            if plugin is None:
                raise ValueError("native first-fetch plugin path is unavailable")
        except (BoundedReadError, OSError, UnicodeError, ValueError, RecursionError):
            self.observation = _NativeObservation("invalid", reason="native_evidence_invalid")
            return
        try:
            source = read_bounded_regular_file(self.source_skill, self.source_size)
            if hashlib.sha256(source).hexdigest() != self.source_sha256:
                raise ValueError("native first-fetch reviewed source changed")
        except (BoundedReadError, OSError, ValueError):
            self.observation = _NativeObservation("invalid", reason="source_changed")
            return
        try:
            previous = self.observation.sample
            if previous is not None and (previous.session, previous.plugin, previous.prefix) != (session, plugin, prefix):
                raise ValueError("native first-fetch initialization changed during measurement")
            current = _NativePluginSample(session, plugin, prefix,
                _sample_native_file(self.scratch, plugin / plugin_startup.ORIGIN_FILENAME, self.marker_size),
                _sample_native_file(self.scratch, plugin / "skills/agent-integration/SKILL.md", self.source_size))
            if self.observation.sample == current:
                self.observation = _NativeObservation("captured", current)
            else:
                self.observation = _NativeObservation("pending", current)
        except FileNotFoundError:
            # A missing leaf inside a retained root is not an expired session
            # directory. lstat does not follow an unsafe replacement symlink.
            try:
                plugin.lstat()
            except FileNotFoundError:
                self.observation = _NativeObservation("invalid", reason="window_unobserved")
            except OSError:
                self.observation = _NativeObservation("invalid", reason="native_evidence_invalid")
            else:
                self.observation = _NativeObservation("invalid", reason="native_evidence_invalid")
        except (BoundedReadError, OSError, UnicodeError, ValueError, RecursionError):
            # Observation failures never abandon an admitted task mid-run.
            self.observation = _NativeObservation("invalid", reason="native_evidence_invalid")

    def require_valid_state(self) -> None:
        if self.observation.state == "invalid":
            raise FirstFetchObservationUnverified(self.observation.reason or "native_evidence_invalid")

    def verified_files(self, *, session: str, plugin: Path) -> tuple[bytes, bytes]:
        observed = self.observation
        self.require_valid_state()
        if observed.state != "captured" or observed.sample is None:
            raise FirstFetchObservationUnverified("window_unobserved")
        try:
            data = read_bounded_regular_file(self.transcript, MAX_FIRST_FETCH_PROGRESS_BYTES)
            identity = _root_plugin_prefix(data)
        except (BoundedReadError, UnicodeError, ValueError, RecursionError) as error:
            raise FirstFetchObservationUnverified("native_evidence_invalid") from error
        sample = observed.sample
        if (identity is None or identity[:2] != (sample.session, sample.plugin) or
                identity[2] != sample.prefix or not data.startswith(sample.prefix) or
                (session, plugin) != (sample.session, sample.plugin)):
            raise FirstFetchObservationUnverified("native_evidence_invalid")
        return sample.marker.data, sample.skill.data
