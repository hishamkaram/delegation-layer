"""Set up the owned candidate skill workspace and source."""

import hashlib
from pathlib import Path
import tempfile
import unittest


class CandidateCase(unittest.TestCase):
    def setUp(self):
        temporary = tempfile.TemporaryDirectory(prefix="delegate-candidate-context-")
        self.addCleanup(temporary.cleanup)
        self.root = Path(temporary.name)
        self.source = self.root / "source"
        self.source_skill = self.source / "skills/agent-integration/SKILL.md"
        self.source_skill.parent.mkdir(parents=True)
        self.text = "# Candidate skill\nRead the source.\nAllocate authorized work only.\n"
        self.source_skill.write_text(self.text)
        self.workspace = self.root / "workspace"
        self.skill = self.workspace / ".agents/skills/agent-integration/SKILL.md"
        self.skill.parent.mkdir(parents=True)
        self.skill.write_text(self.text)
        self.controls = {"candidate_skill": str(self.skill), "selection": "invocation-skill-overrides",
                         "skill_sha256": hashlib.sha256(self.text.encode()).hexdigest()}
        self.transcript = self.root / "stdout.txt"

    def context(self, paths):
        lines = ["### Available skills", "- `r0` = `" + str(self.workspace / ".agents/skills") + "`"]
        lines.extend("- agent-integration: candidate (file: " + path + ")" for path in paths)
        return [{"role": "developer", "content": [{"type": "input_text", "text": "\n".join(lines)}]}]
