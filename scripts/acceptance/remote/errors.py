"""Failures reported by the SSH acceptance driver."""

from __future__ import annotations


class AcceptanceError(RuntimeError):
    """A concrete acceptance failure, with owned resources retained if needed."""
