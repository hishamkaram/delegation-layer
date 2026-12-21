"""Read routing fixture inputs and write create-once attempt records."""

from pathlib import Path
import json
from scripts.acceptance.evidence.digests import sha


def digest(path: Path) -> str:
    return sha(path.read_bytes())


def read_json(path):
    return json.loads(path.read_text(encoding="utf-8"))


def write_json(path, value):
    with path.open("x", encoding="utf-8") as stream:
        json.dump(value, stream, indent=2)
        stream.write("\n")
