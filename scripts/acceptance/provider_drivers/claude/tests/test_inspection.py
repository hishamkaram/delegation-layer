"""Bind expected inspection inputs to the selected installation."""

from __future__ import annotations
from pathlib import Path
import tempfile
import unittest
import sys

repository_root = str(Path(__file__).resolve().parents[5])
if repository_root not in sys.path:
    sys.path.insert(0, repository_root)

from scripts.acceptance.evidence import encoding as evidence_encoding
from scripts.acceptance.evidence import files as evidence_files
from scripts.acceptance.supervisor import config_policy as supervisor_config_policy
from scripts.acceptance.provider_drivers.claude import constants as claude_constants
from scripts.acceptance.provider_drivers.claude import runtime as claude_runtime
from scripts.acceptance.evidence.digests import sha


class InspectionBindingTests(unittest.TestCase):
    def test_expected_inspection_binding_matches_native_runtime_and_go_hashes(self):
        with tempfile.TemporaryDirectory() as temporary:
            root = Path(temporary)
            base = root / "pueue"
            (base / "state").mkdir(parents=True)
            (base / "run").mkdir()
            config = root / "pueue.yml"
            evidence_files.write_json(config, supervisor_config_policy.config_for(base))
            pueue = root / "pueue-bin"
            runner = root / "delegate-run"
            claude = root / "claude"
            for path, content in ((pueue, b"pueue"), (runner, b"runner"),
                                  (claude, b"claude")):
                path.write_bytes(content)
                path.chmod(0o700)
            home = root / "home"
            home.mkdir()
            workspace = root / "workspace"
            workspace.mkdir()
            environment = {"HOME": str(home), "PATH": "/usr/bin", "USER": "fixture-user", "LANG": "C",
                           "XDG_CONFIG_HOME": str(root / "config")}

            binding = claude_runtime.expected_claude_inspection_binding(
                pueue=pueue, config=config, base=base, config_digest=evidence_files.digest(config), workspace=workspace,
                executable=claude,
                runner=runner, environment=environment, pueue_version="pueue fixture")
            definition = {
                "revision": claude_constants.RUNTIME_INSPECTION_REVISION,
                "executable": str(claude.resolve()),
                "executable_sha256": "",
                "arguments": None,
                "directory": str(workspace.resolve()),
                "environment": ["HOME=" + str(home), "LANG=C", "PATH=/usr/bin",
                                "USER=fixture-user", "XDG_CONFIG_HOME=" + str(root / "config")],
                "output_limit": 1 << 20,
                "runtime": {
                    "executable": str(claude.resolve()),
                    "executable_sha256": "",
                    "directory": str(workspace.resolve()),
                    "environment": ["HOME=" + str(home), "LANG=C", "PATH=/usr/bin",
                                    "USER=fixture-user", "XDG_CONFIG_HOME=" + str(root / "config")],
                    "help_args": None,
                    "required_flags": list(claude_constants.RUNTIME_REQUIRED_FLAGS),
                },
            }
            self.assertEqual(binding["definition_sha256"],
                             sha(evidence_encoding.canonical_go_json(definition)))
            self.assertNotEqual(binding["definition_sha256"],
                                sha(evidence_encoding.canonical_go_json(definition, newline=False)))
            self.assertEqual(binding["helper_executable"], str(claude.resolve()))
            self.assertEqual(binding["worker_executable"], str(runner.resolve()))
            self.assertEqual(binding["environment"], definition["environment"])
            supervisor = binding["supervisor"]
            assert isinstance(supervisor, dict)
            self.assertEqual(supervisor["config_digest"], evidence_files.digest(config))
            self.assertEqual(supervisor["endpoint"],
                             "unix:" + str(base.resolve() / "run" / "p.sock"))

    def test_expected_inspection_binding_keeps_native_discovery_without_secrets(self):
        with tempfile.TemporaryDirectory() as temporary:
            root = Path(temporary)
            base = root / "pueue"
            (base / "state").mkdir(parents=True)
            (base / "run").mkdir()
            config = root / "pueue.yml"
            evidence_files.write_json(config, supervisor_config_policy.config_for(base))
            paths = []
            for name in ("pueue-bin", "delegate-run", "claude"):
                path = root / name
                path.write_bytes(name.encode())
                path.chmod(0o700)
                paths.append(path)
            home = root / "home"
            home.mkdir()
            environment = {"HOME": str(home), "PATH": "/usr/bin", "USER": "bad/user",
                           "XDG_CONFIG_HOME": str(root / "config"),
                           "CLAUDE_CONFIG_DIR": str(root / "claude-config"),
                           "ANTHROPIC_API_KEY": "ambient-secret"}
            binding = claude_runtime.expected_claude_inspection_binding(
                pueue=paths[0], config=config, base=base, config_digest=evidence_files.digest(config), workspace=home,
                executable=paths[2], runner=paths[1], environment=environment,
                pueue_version="pueue fixture")
            observed_environment = binding["environment"]
            assert isinstance(observed_environment, list)
            self.assertIn("XDG_CONFIG_HOME=" + str(root / "config"), observed_environment)
            self.assertIn("CLAUDE_CONFIG_DIR=" + str(root / "claude-config"), observed_environment)
            self.assertNotIn("ANTHROPIC_API_KEY=ambient-secret", observed_environment)


if __name__ == "__main__":
    unittest.main()
