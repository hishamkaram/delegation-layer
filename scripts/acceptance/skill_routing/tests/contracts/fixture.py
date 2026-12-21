"""Isolated workspace, user home and captured routing judgments."""

from pathlib import Path
import tempfile
import unittest
from unittest.mock import patch
import sys

repository_root = str(Path(__file__).resolve().parents[5])
if repository_root not in sys.path:
    sys.path.insert(0, repository_root)

from scripts.acceptance.skill_routing import installations as routing_installations
from scripts.acceptance.skill_routing import records as routing_records
import os


class RoutingCase(unittest.TestCase):
    def setUp(self):
        self.temp = tempfile.TemporaryDirectory()
        self.addCleanup(self.temp.cleanup)
        self.root = Path(self.temp.name).resolve()
        codex_home = patch.dict(os.environ, {"CODEX_HOME": str(self.root / ".codex")})
        codex_home.start()
        self.addCleanup(codex_home.stop)
        home = patch.object(Path, "home", return_value=self.root)
        home.start()
        self.addCleanup(home.stop)
        self.case: dict[str, object] = {"name": "review", "prompt": "Ask Codex for a review.", "external": True}
        self.candidate = self.root / "delegate-candidate"
        self.candidate.write_text("test candidate executable")
        self.candidate.chmod(0o700)

    def receipt(self, case=None, mode="live", fixture_scenario=None):
        case = self.case if case is None else case
        name = case["name"]
        if not isinstance(name, str):
            raise AssertionError("routing fixture case name is not text")
        run = self.root / (name + "-1")
        run.mkdir()
        (run / "stdout.txt").write_text('tool call evidence\n')
        routing_records.write_json(run / "receipt.json", {
            "status": "unreviewed", "case": case, "harness": "codex", "repetition": 1,
            "mode": mode, "model_requested": None, "budget_seconds": 180,
            "candidate": routing_installations.candidate_digests(),
            "fixture_scenario": fixture_scenario, "team_scenario": case.get("team_scenario"),
            "stdout.txt_sha256": routing_records.digest(run / "stdout.txt")})
        return run

    def judgment(self, run, status="passed"):
        routing_records.write_json(run / "judgment.json", {
            "status": status, "receipt_sha256": routing_records.digest(run / "receipt.json"),
            "evidence": "stdout.txt:1 has the observed tool call; full transcript reviewed."})
