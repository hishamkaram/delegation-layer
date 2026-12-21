"""Record exact arguments handed to Python by the single-provider shell launcher."""

import os
from pathlib import Path
import tempfile
import unittest

from scripts.acceptance.processes.control.run import run_bounded_command


WRAPPER = Path(__file__).resolve().parents[4] / "scripts/acceptance/native/run.sh"


class WrapperFixture(unittest.TestCase):
    def invoke(self, provider: str, model_key: str, *options: str) -> list[str]:
        with tempfile.TemporaryDirectory() as temporary:
            directory = Path(temporary)
            interpreter = directory / "python3"
            interpreter.write_text('#!/bin/sh\nprintf "%s\\n" "$@"\n')
            interpreter.chmod(0o700)
            env = dict(os.environ)
            env.update({"PATH": str(directory) + os.pathsep + env["PATH"],
                        model_key: "gateway/exact-alias"})
            result = run_bounded_command(
                ["/bin/sh", str(WRAPPER), provider, *options], env,
                max_output=4096, capture=True,
            )
            self.assertEqual(result.exit_code, 0)
            return result.output.decode().splitlines()
