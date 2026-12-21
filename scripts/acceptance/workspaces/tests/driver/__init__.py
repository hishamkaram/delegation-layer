"""Workspace acceptance driver tests."""

from pathlib import Path
import sys

repository_root = str(Path(__file__).resolve().parents[5])
if repository_root not in sys.path:
    sys.path.insert(0, repository_root)
