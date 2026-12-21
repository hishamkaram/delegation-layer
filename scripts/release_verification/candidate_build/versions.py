"""Parse native tool version banners and enforce the exact Go pin."""

from __future__ import annotations

import re

from scripts.release_verification.candidate.codec import VERSION_RE
from scripts.acceptance.evidence.source import text
from scripts.acceptance.evidence.source import VerificationError
from scripts.release_verification.candidate_build.plan import STAGE


_GO_VERSION = re.compile(rb"go version go(\d+\.\d+\.\d+) \S+/\S+\n?")


_NODE_VERSION = re.compile(rb"v(\d+\.\d+\.\d+)\n?")


_PYTHON_VERSION = re.compile(rb"Python (\d+\.\d+\.\d+)\n?")


_GORELEASER_VERSION = re.compile(rb"^GitVersion:\s+v?(\d+\.\d+\.\d+)\s*$", re.MULTILINE)


def _whole_output(pattern: re.Pattern[bytes], output: bytes, code: str) -> str:
    match = pattern.fullmatch(output)
    if match is None:
        raise VerificationError(code, STAGE)
    return match.group(1).decode("ascii")


def parse_go_version(output: bytes) -> str:
    return _whole_output(_GO_VERSION, output, "go_version_output_invalid")


def parse_node_version(output: bytes) -> str:
    return _whole_output(_NODE_VERSION, output, "node_version_output_invalid")


def parse_python_version(output: bytes) -> str:
    return _whole_output(_PYTHON_VERSION, output, "python_version_output_invalid")


def parse_goreleaser_version(output: bytes) -> str:
    """Read the GitVersion line of the multi-line banner `goreleaser --version` prints."""
    matches = _GORELEASER_VERSION.findall(output)
    if len(matches) != 1:
        raise VerificationError("goreleaser_version_output_invalid", STAGE)
    return matches[0].decode("ascii")


def parse_go_pin(data: bytes) -> str:
    """Read the one stable X.Y.Z line the source commit pins for Go."""
    if not data.endswith(b"\n") or b"\n" in data[:-1]:
        raise VerificationError("go_pin_invalid", STAGE)
    return text(data[:-1].decode("ascii", errors="replace"), VERSION_RE, STAGE)


def require_pinned_go(observed: str, pin: str) -> None:
    if observed != pin:
        raise VerificationError("go_toolchain_pin_mismatch", STAGE)
