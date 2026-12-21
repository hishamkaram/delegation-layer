"""Tap tree, blob replies and acknowledgement fixtures."""

from __future__ import annotations

from scripts.release_verification.publication import tap as tap
from scripts.release_verification.publication import branch as tap_branch
from scripts.release_verification.published.skill import git_blob_sha


FORMULA = b'class DelegationLayer < Formula\n  desc "Delegation layer"\n  version "0.1.37"\nend\n'


OLD = b'class DelegationLayer < Formula\n  version "0.1.36"\nend\n'


REPO = tap.TAP_REPOSITORY


TREE = f"GET repos/{REPO}/git/trees/main?recursive=1"


PUT = f"PUT repos/{REPO}/contents/{tap_branch.FORMULA_PATH}"


def blob(content: bytes) -> str:
    return f"GET repos/{REPO}/git/blobs/{git_blob_sha(content)}"


# Replies are consumed in order per "METHOD endpoint"; an unrouted request fails like a refused API call.
_FAKE_TAP_GH = """#!{python}
import json, os, sys
argv = sys.argv[1:]
key = argv[2] + " " + argv[7]
body = None
if "--input" in argv:
    with open(argv[argv.index("--input") + 1]) as source:
        body = json.load(source)
with open(os.environ["TAP_LOG"], "a") as log:
    log.write(json.dumps({{"key": key, "body": body}}) + "\\n")
with open(os.environ["TAP_ROUTES"]) as source:
    routes = json.load(source)
queue = routes.get(key) or []
if not queue:
    sys.stderr.write("fixture: no route\\n")
    sys.exit(1)
reply = queue.pop(0)
with open(os.environ["TAP_ROUTES"], "w") as sink:
    json.dump(routes, sink)
if "write" in reply:
    with open(reply["write"][0], "w") as target:
        target.write(reply["write"][1])
if "exit" in reply:
    sys.stderr.write("fixture: HTTP failure\\n")
    sys.exit(reply["exit"])
sys.stdout.buffer.write(bytes.fromhex(reply["raw"]) if "raw" in reply else json.dumps(reply["json"]).encode())
"""


def listing(*entries: tuple[str, str, str, str], truncated: object = False) -> dict:
    """A tree reply of (path, mode, type, sha) rows."""
    return {"json": {"sha": "9" * 40, "truncated": truncated, "tree": [
        {"path": path, "mode": mode, "type": kind, "sha": sha} for path, mode, kind, sha in entries]}}


def formula_row(content: bytes, *, mode: str = "100644", kind: str = "blob") -> tuple[str, str, str, str]:
    return (tap_branch.FORMULA_PATH, mode, kind, git_blob_sha(content))


README = ("README.md", "100644", "blob", "1" * 40)


def raw(content: bytes) -> dict:
    return {"raw": content.hex()}


def ack(data: bytes, **changes: object) -> dict:
    reply = {"content": {"path": tap_branch.FORMULA_PATH, "type": "file", "sha": git_blob_sha(data)},
             "commit": {"sha": "8" * 40}}
    reply.update(changes)
    return {"json": reply}
