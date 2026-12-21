"""Identify the native release platform and normalized archive architecture."""

from __future__ import annotations

import platform

from scripts.acceptance.evidence.source import VerificationError


def platform_identity() -> dict[str, str]:
    os_name = {"Linux": "Linux", "Darwin": "Darwin"}.get(platform.system())
    arch = {"x86_64": "amd64", "amd64": "amd64", "aarch64": "arm64", "arm64": "arm64"}.get(
        platform.machine().lower()
    )
    if os_name is None or arch is None:
        raise VerificationError("unsupported_native_platform", "inspect-platform")
    return {"os": os_name, "kernel": platform.release(), "arch": arch}
