"""Sequence the selected remote scenarios before proving closure."""

from __future__ import annotations
from scripts.acceptance.remote.acknowledgments import exercise_acknowledgments
from scripts.acceptance.remote.origin import configure_origin
from scripts.acceptance.remote.session import Exercise
from scripts.acceptance.remote.snapshot import verify_snapshot
from scripts.acceptance.remote.termination import exercise_expiry
from scripts.acceptance.remote.termination import verify_cancellation


def run_scenarios(run: Exercise, *, expiry_only: bool, ack_only: bool) -> None:
    configure_origin(run)
    if expiry_only:
        exercise_expiry(run)
    elif ack_only:
        exercise_acknowledgments(run)
    else:
        verify_snapshot(run)
        exercise_acknowledgments(run)
        verify_cancellation(run)
        exercise_expiry(run)
    run.verify_closure()
