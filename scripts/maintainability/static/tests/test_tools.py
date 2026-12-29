"""Diagnostic installation preserves mandatory tools and failures stop the sequence."""

from contextlib import ExitStack
import io
from pathlib import Path
import subprocess
import tempfile
import unittest
from unittest import mock

from scripts.maintainability.static import jactionlint, tools, python as pytools, runtime


class InstallationBoundaryTests(unittest.TestCase):
    def test_diagnostic_install_never_touches_mandatory_tools(self):
        for action in ("install", "verify"):
            with self.subTest(action=action), tempfile.TemporaryDirectory() as directory, ExitStack() as patches:
                root = Path(directory)
                requirements = root / "tools/diagnostics/requirements.txt"
                requirements.parent.mkdir(parents=True)
                requirements.write_text("ty==0.0.1 \\\n --hash=sha256:fixture\nzizmor==1.2.3 \\\n --hash=sha256:fixture\n")
                protected = root / "bin/.lint-js/package.json"
                protected.parent.mkdir(parents=True)
                protected.write_bytes(b"mandatory tool state")
                patches.enter_context(mock.patch.object(runtime, "ROOT", root))
                patches.enter_context(mock.patch.object(tools.sys, "argv", ["tools.py", action, "--diagnostic"]))
                commands = patches.enter_context(mock.patch.object(runtime, "checked"))
                banner = patches.enter_context(mock.patch.object(runtime, "require_banner"))
                ty_version = patches.enter_context(mock.patch.object(pytools, "require_ty_version"))
                shellcheck = patches.enter_context(mock.patch.object(tools, "install_shellcheck"))
                node = patches.enter_context(mock.patch.object(tools, "node_tools"))
                self.assertEqual(tools.main(), 0)
                shellcheck.assert_not_called()
                node.assert_not_called()
                self.assertEqual(protected.read_bytes(), b"mandatory tool state")
                ty_version.assert_called_once_with(root / "bin/diagnostics/bin/ty", "0.0.1")
                banner.assert_called_once_with([str(root / "bin/diagnostics/bin/zizmor"), "--version"], "zizmor 1.2.3")
                for call in commands.call_args_list:
                    command = call.args[0]
                    self.assertNotIn(command[0], ("go", "node", "npm", "curl"))
                    self.assertIn(str(root / "bin/diagnostics"), " ".join(command))
                self.assertEqual(commands.call_count, 2 if action == "install" else 0)

    def test_network_installs_run_through_the_shared_retry(self):
        with mock.patch.object(runtime, "checked") as commands, \
                mock.patch.object(pytools, "require_ty_version"), mock.patch.object(runtime, "require_banner"):
            jactionlint.install_jactionlint()
            pytools.python_tools("diagnostics", install=True)
        installs = [call.args[0] for call in commands.call_args_list if "install" in call.args[0]]
        self.assertEqual([install[0] for install in installs], [str(runtime.ROOT / "scripts/tooling/retry.sh")] * 2)
        self.assertEqual(installs[0][1:3], ["go", "install"])
        self.assertEqual(commands.call_args_list[0].kwargs["environment"]["GOTOOLCHAIN"], "local")

    def test_failed_install_is_reported_and_stops_downstream_work(self):
        for diagnostic in (False, True):
            with self.subTest(diagnostic=diagnostic), tempfile.TemporaryDirectory() as directory, ExitStack() as patches:
                root = Path(directory)
                output = io.StringIO()
                arguments = ["tools.py", "install"] + (["--diagnostic"] if diagnostic else [])
                patches.enter_context(mock.patch.object(runtime, "ROOT", root))
                patches.enter_context(mock.patch.object(tools.sys, "argv", arguments))
                patches.enter_context(mock.patch.object(tools.sys, "stderr", output))
                shellcheck = patches.enter_context(mock.patch.object(tools, "install_shellcheck"))
                python = patches.enter_context(mock.patch.object(tools, "python_tools"))
                node = patches.enter_context(mock.patch.object(tools, "node_tools"))
                failure = subprocess.CalledProcessError(23, "fixture-installer")
                if diagnostic:
                    python.side_effect = failure
                else:
                    shellcheck.side_effect = failure
                self.assertEqual(tools.main(), 1)
                self.assertIn("Static analysis tools install failed", output.getvalue())
                self.assertIn("fixture-installer", output.getvalue())
                node.assert_not_called()
                if diagnostic:
                    shellcheck.assert_not_called()
                else:
                    python.assert_not_called()


if __name__ == "__main__":
    unittest.main()
