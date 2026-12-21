"""Isolated executable pairs and command arguments for private dispatch tests."""

from pathlib import Path
import tempfile
import unittest
from unittest.mock import patch
from scripts.acceptance.private_cli import configuration as private_cli_configuration
from scripts.acceptance.private_cli import installation as installation
from scripts.acceptance.private_cli.fixture.tests.installation import materialize_candidate_pair
from scripts.acceptance.private_cli.fixture.tests.installation import materialize_supervisor_pair


class DispatchCase(unittest.TestCase):
    def setUp(self):
        temporary = tempfile.TemporaryDirectory(prefix="delegate-dispatch-args-")
        self.addCleanup(temporary.cleanup)
        self.root = Path(temporary.name).resolve(strict=True)
        self.external_task_id = "b" * 32
        self.private_task_id = "c" * 32
        self.enterContext(patch.object(installation, "build_candidate_pair", side_effect=materialize_candidate_pair))
        self.enterContext(patch.object(installation, "install_supervisor_pair", side_effect=materialize_supervisor_pair))
        self.sources = {}
        for name in ("delegate", "runner", "pueue", "pueued"):
            source = self.root / name
            source.write_text("#!/bin/sh\nexit 0\n")
            source.chmod(0o700)
            self.sources[name] = source

    def arguments(self, total, workers, output=None, scenario="capacity"):
        output = output or (self.root / "receipt.json")
        args = ["acceptance/private_cli/cli.py"]
        for name in ("pueue", "pueued"):
            args.extend(["--" + name, str(self.sources[name])])
        args.extend(["--output", str(output), "--parallel-tasks", str(total)])
        if scenario != private_cli_configuration.EXTERNAL_INSPECTION_HANDOFF_SCENARIO:
            args.append("--runtime-only")
        if scenario != "capacity":
            args.extend(["--scenario", scenario])
        if workers is not None:
            args.extend(["--dispatch-workers", str(workers)])
        return args
