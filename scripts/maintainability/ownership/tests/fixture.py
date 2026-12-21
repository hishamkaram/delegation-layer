"""Submit each isolated source through the real ownership guard."""

from pathlib import Path
import tempfile
import unittest

from scripts.maintainability.ownership import scan


class SourceFixture(unittest.TestCase):
    def violations(self, source: str):
        with tempfile.TemporaryDirectory(prefix="acceptance-ast-") as directory:
            path = Path(directory) / "acceptance_fixture.py"
            path.write_text(source, encoding="utf-8")
            return scan.find_violations((path,))
