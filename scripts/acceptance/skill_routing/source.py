"""Candidate skill roots and evaluation suite location."""

from pathlib import Path


REPO = Path(__file__).resolve().parents[3]
CASES = REPO / "skills/agent-integration/evals/routing.json"
SKILL = REPO / "skills/agent-integration"
