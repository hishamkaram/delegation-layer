"""The shell launcher must report a failed directory resolution."""

from pathlib import Path
import os
import subprocess
import tempfile
import unittest


class PueueLauncherTests(unittest.TestCase):
    def test_download_script_does_not_mask_command_substitution_failure(self):
        with tempfile.TemporaryDirectory() as directory:
            stub = Path(directory) / "dirname"
            stub.write_text("#!/bin/sh\nexit 71\n")
            stub.chmod(0o755)
            installer = Path(directory) / "python3"
            installer.write_text("#!/bin/sh\nexit 72\n")
            installer.chmod(0o755)
            result = subprocess.run(["bash", str(Path(__file__).resolve().parents[3] / "scripts/fetch-pueue-assets.sh"), directory],
                                    env={**os.environ, "PATH": directory + os.pathsep + os.environ["PATH"]},
                                    capture_output=True, text=True, check=False, timeout=10)
            self.assertEqual(result.returncode, 71, result.stderr)


if __name__ == "__main__":
    unittest.main()
