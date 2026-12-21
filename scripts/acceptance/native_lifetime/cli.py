#!/usr/bin/env python3
"""Run and validate the native lifetime backend proof for this host."""

from __future__ import annotations

import sys
from pathlib import Path

if __package__ in {None, ""}:
    _ENTRY_ROOT = str(Path(__file__).resolve().parents[3])
    sys.path[:] = [_ENTRY_ROOT, *(value for value in sys.path[1:] if value != _ENTRY_ROOT)]


import argparse
import os
import platform
import shutil
import uuid


from scripts.acceptance.directories.operations import DirectoryOwner
from scripts.acceptance.processes.control.contracts import BoundedCommandError
from scripts.acceptance.processes.diagnostics import note_cleanup_failures
from scripts.acceptance.processes.operations import Processes
from scripts.acceptance.processes.control.run import run_bounded_command

from scripts.acceptance.native_lifetime.contract import native_go_architecture, validate_receipt
from scripts.acceptance.native_lifetime.fingerprint import source_fingerprint
from scripts.acceptance.native_lifetime.receipt import read_receipt


RECEIPT_ENV = "DELEGATE_NATIVE_LIFETIME_RECEIPT"


def native_os() -> str:
    current = platform.system()
    if current == "Linux":
        return "linux"
    if current == "Darwin":
        return "darwin"
    raise RuntimeError("native lifetime proof supports Linux and macOS only")


def run_gate(output: Path, root: Path) -> int:
    output = Path(os.path.abspath(output))
    output.parent.mkdir(parents=True, exist_ok=True)
    # The caller selected this receipt. Only the producer owns any temporary sibling.
    output.unlink(missing_ok=True)

    host_os = native_os()
    env = os.environ.copy()
    go_host_result = run_bounded_command(
        ["go", "env", "GOHOSTOS", "GOHOSTARCH", "GOOS", "GOARCH"], env,
        cwd=root, capture=True, max_output=64 * 1024,
    )
    if go_host_result.exit_code != 0:
        raise RuntimeError("Go could not report the native proof host configuration")
    go_host = go_host_result.output.decode("utf-8").splitlines()
    if len(go_host) != 4 or go_host[0] != host_os or go_host[2] != go_host[0] or go_host[3] != go_host[1]:
        raise RuntimeError("Go is configured for a non-native host; refusing cross-compiled proof")
    if native_go_architecture(platform.machine()) != go_host[1]:
        raise RuntimeError("Go host architecture does not match the native runner")

    revision, package_hash, gate_hash = source_fingerprint(root)
    env["GOOS"] = go_host[0]
    env["GOARCH"] = go_host[1]
    env[RECEIPT_ENV] = str(output)
    env["DELEGATE_NATIVE_PROOF_REVISION"] = revision
    env["DELEGATE_NATIVE_PROOF_PACKAGE_SHA256"] = package_hash
    env["DELEGATE_NATIVE_PROOF_GATE_SHA256"] = gate_hash
    go_executable = shutil.which("go", path=env.get("PATH"))
    if go_executable is None:
        raise RuntimeError("Go executable is unavailable for the native proof")
    capture_directory = output.parent / ("proof-processes-" + uuid.uuid4().hex)
    ownership = DirectoryOwner()
    try:
        processes = Processes(capture_directory, environment=env, owner=ownership)
        process = processes.start(
            "native-lifetime", [str(Path(go_executable).absolute()), "test", "-count=1", "-run",
                                "^TestNativeBackendProof$", "./internal/lifetime"], cwd=root,
        )
        # Go owns its ten-minute test timeout. Observation expiry never signals a
        # native scope; retain its exact capture and handle for diagnosis instead.
        code = process.wait(timeout=660, expected=None)
        sys.stdout.write(process.output().decode("utf-8", errors="replace"))
        sys.stderr.write(process.stderr_path.read_text(encoding="utf-8", errors="replace"))
    except BaseException as primary:
        # Setup itself can leave a published capture with provisional pins.
        notice = f"native lifetime proof capture path: {capture_directory}"
        try:
            ownership.release()
        except BaseException as cleanup:
            note_cleanup_failures(primary, [("capture release", cleanup)])
            notice += " (capture release failed)"
        try:
            print(notice, file=sys.stderr)
        except (OSError, ValueError) as diagnostic:
            note_cleanup_failures(primary, [("capture reporting", diagnostic)])
        raise
    else:
        ownership.release()
        print(f"native lifetime proof process evidence: {capture_directory}", file=sys.stderr)
    receipt, receipt_errors = read_receipt(output)
    if receipt_errors:
        for error in receipt_errors:
            print(f"native lifetime proof: {error}", file=sys.stderr)
        return code or 1
    validation_errors = validate_receipt(receipt, host_os, go_host[1], (revision, package_hash, gate_hash))
    for error in validation_errors:
        print(f"native lifetime proof: {error}", file=sys.stderr)
    if code != 0 or validation_errors:
        return code or 1
    print(f"native lifetime proof receipt: {output}")
    return 0


def main() -> int:
    parser = argparse.ArgumentParser(prog='acceptance-native-lifetime', description=__doc__)
    parser.add_argument(
        "--output",
        default=os.environ.get(RECEIPT_ENV, "bin/native-lifetime-proof/receipt.json"),
        help="absolute or repository-relative receipt path",
    )
    arguments = parser.parse_args()
    root = Path(__file__).resolve().parents[3]
    output = Path(arguments.output)
    if not output.is_absolute():
        output = root / output
    try:
        return run_gate(output, root)
    except (OSError, RuntimeError, UnicodeError, BoundedCommandError) as error:
        print(f"native lifetime proof: {error}", file=sys.stderr)
        return 1


if __name__ == "__main__":
    raise SystemExit(main())
