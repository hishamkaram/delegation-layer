"""Prove a native-only plugin inventory before a first-fetch attempt."""

from dataclasses import dataclass
import hashlib
import json
from pathlib import Path
import re

from scripts.acceptance.evidence.bounded_files import BoundedReadError, read_bounded_regular_file


class FirstFetchProfileUnverified(ValueError):
    """The selected native context has not proven its native-only plugin baseline."""


MAX_PLUGIN_INVENTORY_BYTES = 128 * 1024
_BUILTIN_PLUGIN_ID = re.compile(r"[A-Za-z0-9][A-Za-z0-9._-]*@builtin\Z")


@dataclass(frozen=True)
class NativePluginBaseline:
    sha256: str
    builtin_ids: tuple[str, ...]


def unique_inventory_object(pairs: list[tuple[str, object]]) -> dict[str, object]:
    record: dict[str, object] = {}
    for key, value in pairs:
        if key in record:
            raise ValueError("native plugin inventory has duplicate fields")
        record[key] = value
    return record


def _builtin_plugin_ids(inventory: object) -> tuple[str, ...]:
    if not isinstance(inventory, list):
        raise FirstFetchProfileUnverified("native plugin inventory must be an array")
    identities: set[str] = set()
    for entry in inventory:
        if not isinstance(entry, dict):
            raise FirstFetchProfileUnverified("native plugin inventory contains a malformed record")
        identity = entry.get("id")
        # Claude reserves the builtin namespace; enablement and display metadata
        # do not establish provenance. See plugins/marketplace-reference#reserved-names.
        if (not isinstance(identity, str) or _BUILTIN_PLUGIN_ID.fullmatch(identity) is None or
                identity in identities or not isinstance(entry.get("version"), str) or
                not isinstance(entry.get("scope"), str) or not isinstance(entry.get("enabled"), bool)):
            raise FirstFetchProfileUnverified("native plugin inventory has external, ambiguous or malformed plugins")
        if "installPath" in entry or "mcpServers" in entry:
            raise FirstFetchProfileUnverified("native built-in plugin has ambiguous installed origin")
        identities.add(identity)
    return tuple(sorted(identities))


def require_native_plugin_baseline(path: Path) -> NativePluginBaseline:
    """Bind the native inventory bytes and derive only validated public built-in IDs."""
    try:
        data = read_bounded_regular_file(path, MAX_PLUGIN_INVENTORY_BYTES)
        inventory = json.loads(data, object_pairs_hook=unique_inventory_object)
    except (BoundedReadError, UnicodeError, ValueError, RecursionError) as error:
        raise FirstFetchProfileUnverified("native plugin inventory is unavailable or malformed") from error
    return NativePluginBaseline(hashlib.sha256(data).hexdigest(), _builtin_plugin_ids(inventory))


def prepare_first_fetch(owner, executable: str) -> dict[str, object]:
    """Check this invocation's profile/cwd before serving a ZIP or starting a model."""
    try:
        help_path = owner.capture("prepared-plugin-list-help", [executable, "plugin", "list", "--help"])
        help_text = read_bounded_regular_file(help_path, MAX_PLUGIN_INVENTORY_BYTES).decode("utf-8")
        if "--json" not in help_text:
            raise FirstFetchProfileUnverified("installed Claude lacks native JSON plugin inventory")
        inventory = owner.capture("prepared-plugin-inventory", [executable, "plugin", "list", "--json"])
        baseline = require_native_plugin_baseline(inventory)
        return {"first_fetch_inventory_sha256": baseline.sha256,
                "first_fetch_builtin_ids": list(baseline.builtin_ids)}
    except (BoundedReadError, OSError, UnicodeError, ValueError, RuntimeError) as error:
        raise FirstFetchProfileUnverified("native-only first-fetch plugin baseline was not verified") from error
