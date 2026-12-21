"""A default acceptance parent is shared, even when a run creates it first."""

from pathlib import Path
import tempfile
import unittest
from unittest.mock import patch

from scripts.acceptance.provider_drivers.claude import runner as claude
from scripts.acceptance.provider_drivers.codex import runner as codex
from scripts.acceptance.testing.resources import DirectoryPinOwner


class SharedParentTests(unittest.TestCase):
    def test_rolling_back_first_run_preserves_peer_and_unrelated_application_data(self):
        for provider in ("codex", "claude"):
            for existing in (True, False):
                with self.subTest(provider=provider, existing=existing):
                    root = Path(self.enterContext(tempfile.TemporaryDirectory(dir=Path.home()))).resolve()
                    state = root / "Library" / "Application Support" / "delegation-layer-acceptance"
                    workspace = root / "Active-Projects" / "delegation-layer-acceptance"
                    if existing:
                        state.mkdir(parents=True)
                        if provider == "codex":
                            workspace.mkdir(parents=True)
                    with (
                        patch.object(claude, "DEFAULT_STATE_PARENT", state),
                        patch.object(claude, "host_home_directory", return_value=root),
                        patch.object(claude, "native_account_acceptance_environment", return_value={}),
                        patch.object(codex, "DEFAULT_STATE_PARENT", state),
                        patch.object(codex, "DEFAULT_WORKSPACE_PARENT", workspace),
                    ):
                        first = self.initialize(provider, root / "first")
                        second = self.initialize(provider, root / "second")

                    sentinel = state.parent / "different-app"
                    sentinel.write_text("untouched")
                    self.assertTrue(second.state.is_dir())
                    first._constructor_ownership.rollback()
                    self.assertFalse(first.state.exists())
                    self.assertTrue(second.state.is_dir())
                    if isinstance(second, codex.CodexAcceptance):
                        self.assertTrue(second.workspace.is_dir())
                        self.assertTrue(second.sibling.is_dir())
                    self.assertEqual(sentinel.read_text(), "untouched")
                    second._constructor_ownership.rollback()
                    self.assertTrue(state.is_dir())
                    self.assertEqual(list(state.iterdir()), [])
                    if provider == "codex":
                        self.assertEqual(list(workspace.iterdir()), [])
                    self.assertEqual(sentinel.read_text(), "untouched")

    def initialize(self, provider: str, output: Path):
        output.mkdir()
        if provider == "claude":
            run = claude.ClaudeAcceptance.__new__(claude.ClaudeAcceptance)
            run._constructor_ownership = DirectoryPinOwner(self)
            run._initialize_state()
            return run
        owner = codex.CodexAcceptance.__new__(codex.CodexAcceptance)
        owner._constructor_ownership = DirectoryPinOwner(self)
        owner.output = output
        owner.environment = {"HOME": str(output.parent)}
        owner._initialize_roots()
        return owner
