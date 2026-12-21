"""Bind a native first-fetch observation and replay its retained bytes."""

import base64
from collections.abc import Mapping
from dataclasses import dataclass
import hashlib
import json
from pathlib import Path
import re

from scripts.acceptance.evidence.bounded_files import BoundedReadError, read_bounded_regular_file
from scripts.acceptance.evidence.files import digest as evidence_digest
from scripts.acceptance.evidence.files import write_json
from scripts.acceptance.skill_routing import plugin_startup
from scripts.acceptance.skill_routing.firstfetch.identity import first_fetch_plugin
from scripts.acceptance.skill_routing.firstfetch.inventory import require_native_plugin_baseline
from scripts.acceptance.skill_routing.firstfetch.observation import FirstFetchObserver
from scripts.acceptance.skill_routing.transcript import read_events, verify_run


MAX_FIRST_FETCH_SNAPSHOT_METADATA_BYTES = 64 * 1024


@dataclass(frozen=True)
class _FirstFetchContext:
    source: bytes
    plugin: Path | None
    marker: bytes
    builtin_ids: tuple[str, ...]
    session: str


def _first_fetch_context(controls: Mapping[str, object], transcript: Path, *, source_skill: Path,
                         fetch: Mapping[str, object], inventory: Path,
                         expected_state: str) -> _FirstFetchContext:
    """Derive the native origin and current source from bound controls and transcript."""
    count, length, digest = fetch.get("request_count"), fetch.get("length"), fetch.get("sha256")
    if (controls.get("selection") != "invocation-plugin-url" or fetch.get("status") != "served"
            or type(count) is not int or count < 1 or type(length) is not int or length < 1
            or not isinstance(digest, str) or re.fullmatch(r"[0-9a-f]{64}", digest) is None):
        raise ValueError("first-fetch acceptance lacks a completed native archive fetch")
    if expected_state not in {"loaded", "not-loaded", "either"}:
        raise ValueError("invalid expected first-fetch startup state")
    baseline = require_native_plugin_baseline(inventory)
    if baseline.sha256 != controls.get("first_fetch_inventory_sha256"):
        raise ValueError("first-fetch native plugin inventory evidence changed")
    # Historical successful receipts had a genuinely empty list and no ID view.
    # A nonempty native baseline must carry its exact derived public ID list.
    if controls.get("first_fetch_builtin_ids", []) != list(baseline.builtin_ids):
        raise ValueError("first-fetch native built-in inventory evidence changed")
    origin = controls.get("first_fetch_origin")
    if not isinstance(origin, str):
        raise ValueError("first-fetch archive origin is unavailable")
    expected_marker = plugin_startup.origin_bytes(origin)
    try:
        source = read_bounded_regular_file(source_skill, source_skill.stat().st_size)
    except BoundedReadError as error:
        raise ValueError("first-fetch source skill is not a bounded regular file") from error
    if hashlib.sha256(source).hexdigest() != controls.get("skill_sha256"):
        raise ValueError("first-fetch candidate no longer matches current source")
    initializations = [event for event in read_events(transcript)
                       if event.get("type") == "system" and event.get("subtype") == "init"]
    session, plugin = first_fetch_plugin(initializations)
    state = "loaded" if plugin is not None else "not-loaded"
    if expected_state not in {state, "either"}:
        raise ValueError("first-fetch startup did not match the selected expected state")
    return _FirstFetchContext(source, plugin, expected_marker, baseline.builtin_ids, session)


def _first_fetch_observation(context: _FirstFetchContext, controls: Mapping[str, object], transcript: Path,
                             source_skill: Path, require_read: bool,
                             marker: bytes, skill: bytes) -> dict[str, object]:
    # Keep historical empty-baseline observation equality during summary replay.
    baseline = {"native_builtin_ids": list(context.builtin_ids)} if context.builtin_ids else {}
    if context.plugin is None:
        return {**baseline, "startup_state": "not-loaded", "fetch_observed": True,
                "candidate_read": False, "read_required": require_read,
                "native_context_verified": False, "native_hook_observed": False,
                "native_fetched_origin_verified": False, "loading_reason": "unverified"}
    if marker != context.marker:
        raise ValueError("first-fetch loaded plugin origin does not match the served archive")
    if skill != context.source:
        raise ValueError("first-fetched native candidate does not match current source")
    observation = verify_run(
        "claude", {**controls, "candidate_skill": str(context.plugin / "skills/agent-integration/SKILL.md")},
        transcript, source_skill=source_skill, require_read=require_read,
    )
    return {**baseline, "startup_state": "loaded", "fetch_observed": True,
            "native_fetched_origin_verified": True, **observation}


def verify_first_fetch(controls: Mapping[str, object], transcript: Path, *, source_skill: Path,
                       fetch: Mapping[str, object], inventory: Path, require_read: bool,
                       expected_state: str, snapshot: Path | None = None,
                       observer: FirstFetchObserver | None = None) -> dict[str, object]:
    """Verify actual native files once, optionally preserving only measured data."""
    if observer is not None:
        observer.require_valid_state()
    context = _first_fetch_context(controls, transcript, source_skill=source_skill, fetch=fetch,
                                   inventory=inventory, expected_state=expected_state)
    if context.plugin is None:
        return _first_fetch_observation(context, controls, transcript, source_skill, require_read, b"", b"")
    if observer is not None:
        marker, skill = observer.verified_files(session=context.session, plugin=context.plugin)
    else:
        try:
            marker = read_bounded_regular_file(context.plugin / plugin_startup.ORIGIN_FILENAME, len(context.marker))
        except BoundedReadError as error:
            raise ValueError("first-fetch loaded plugin origin is unverified") from error
        try:
            skill = read_bounded_regular_file(context.plugin / "skills/agent-integration/SKILL.md", len(context.source))
        except BoundedReadError as error:
            raise ValueError("first-fetched native candidate does not match current source") from error
    observation = _first_fetch_observation(context, controls, transcript, source_skill, require_read, marker, skill)
    if snapshot is not None:
        write_json(snapshot, {
            "plugin_path": str(context.plugin), "source_skill_sha256": controls["skill_sha256"],
            "transcript_sha256": evidence_digest(transcript),
            "origin_marker_base64": base64.b64encode(marker).decode("ascii"),
            "candidate_skill_base64": base64.b64encode(skill).decode("ascii"),
        })
    return observation


def read_first_fetch_snapshot(snapshot: Path, source_size: int) -> bytes:
    """Use one data bound for both receipt hashing and later observation replay."""
    # Actual source bytes have exactly this base64 size; allow 64 KiB for the
    # native path, fixed marker, hashes and JSON framing, never an unbounded copy.
    bound = 4 * ((source_size + 2) // 3) + MAX_FIRST_FETCH_SNAPSHOT_METADATA_BYTES
    try:
        return read_bounded_regular_file(snapshot, bound)
    except BoundedReadError as error:
        raise ValueError("first-fetch observed data snapshot is unavailable or malformed") from error


def replay_first_fetch(controls: Mapping[str, object], transcript: Path, *, source_skill: Path,
                       fetch: Mapping[str, object], inventory: Path, require_read: bool,
                       expected_state: str, snapshot: Path) -> dict[str, object]:
    """Recheck retained measured bytes without requiring a live native temp directory."""
    context = _first_fetch_context(controls, transcript, source_skill=source_skill, fetch=fetch,
                                   inventory=inventory, expected_state=expected_state)
    try:
        saved = json.loads(read_first_fetch_snapshot(snapshot, len(context.source)))
    except (UnicodeError, ValueError) as error:
        raise ValueError("first-fetch observed data snapshot is unavailable or malformed") from error
    fields = {"plugin_path", "source_skill_sha256", "transcript_sha256",
              "origin_marker_base64", "candidate_skill_base64"}
    if (context.plugin is None or not isinstance(saved, dict) or set(saved) != fields
            or any(not isinstance(value, str) for value in saved.values())
            or saved["plugin_path"] != str(context.plugin)
            or saved["source_skill_sha256"] != controls.get("skill_sha256")
            or saved["transcript_sha256"] != evidence_digest(transcript)):
        raise ValueError("first-fetch observed data snapshot does not bind this native observation")
    try:
        marker = base64.b64decode(saved["origin_marker_base64"], validate=True)
        skill = base64.b64decode(saved["candidate_skill_base64"], validate=True)
    except ValueError as error:
        raise ValueError("first-fetch observed data snapshot has invalid byte encoding") from error
    return _first_fetch_observation(context, controls, transcript, source_skill, require_read, marker, skill)
