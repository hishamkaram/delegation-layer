"""Bind bounded native observations to routing receipt hashes."""

from pathlib import Path
import hashlib
from scripts.acceptance.skill_routing.firstfetch import receipt as fetch_receipt
import scripts.acceptance.skill_routing.plugin_startup as plugin_startup
from scripts.acceptance.skill_routing.records import digest
from scripts.acceptance.skill_routing import source as routing_source


def _routing_artifact_digest(run: Path, name: str) -> str:
    """New native-selected data evidence must pass its bound before receipt hashing."""
    if name == "plugin-first-fetch.json":
        data = fetch_receipt.read_first_fetch_snapshot(run / name, (routing_source.SKILL / "SKILL.md").stat().st_size)
    elif name == "plugin-fetch.jsonl":
        data = plugin_startup.read_fetch_record(run / name)
    else:
        return digest(run / name)
    return hashlib.sha256(data).hexdigest()
