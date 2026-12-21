#!/usr/bin/env python3
"""Verify an exact release archive and atomically record sanitized evidence."""

from __future__ import annotations

from pathlib import Path
import sys

if __package__ in {None, ""}:
    sys.path.insert(0, str(Path(__file__).resolve().parent.parent))


from scripts.release_verification.cli import main


if __name__ == "__main__":
    raise SystemExit(main())
