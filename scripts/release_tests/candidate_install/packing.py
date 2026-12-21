"""Pack the local candidate source in isolated npm directories."""

from __future__ import annotations

from pathlib import Path
import json
import shutil

from scripts.acceptance.evidence.source import command
from scripts.release_verification.receipt import new_receipt
from scripts.release_verification.published.environment import npm_environment
from scripts.release_verification.ports import ConsumerPorts
from scripts.release_verification.searchpath import tool_path
from scripts.release_tests.candidate_install.distribution import REPO_ROOT


def pack_checkout(destination: Path, scratch: Path) -> Path:
    """npm pack of this checkout through the shared bounded runner, outside the repo tree."""
    npm = shutil.which("npm")
    home, cache = scratch / "home", scratch / "cache"
    for directory in (home, cache):
        directory.mkdir()
    user_rc, global_rc = scratch / "user.npmrc", scratch / "global.npmrc"
    for config in (user_rc, global_rc):
        config.write_bytes(b"")
    env = npm_environment(
        path=tool_path(ConsumerPorts(run=command, which=shutil.which), ("npm", "node")), home=str(home),
        cache=str(cache), user_npmrc=str(user_rc), global_npmrc=str(global_rc), inherited={})
    receipt = new_receipt("candidate-install-pack", "v0.0.0", "a" * 40)
    assert npm is not None, "npm prerequisite was not resolved"
    output = command(receipt, "npm-pack", [
        npm, "pack", "--ignore-scripts", "--json", "--pack-destination", str(destination)],
        env, capture=True, timeout=180, cwd=REPO_ROOT)
    document = json.loads(output)
    entry = next(iter(document.values())) if isinstance(document, dict) else document[0]
    return destination / entry["filename"]
