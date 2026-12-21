"""Pinned CCR provider, CI probe selection and artifact retention."""

import json
from pathlib import Path
import unittest


class FixtureWorkflowTests(unittest.TestCase):
    def test_provider_lock_covers_each_supported_native_platform(self):
        directory = Path(__file__).resolve().parents[5] / "tools/ccr-provider"
        manifest = json.loads((directory / "package.json").read_text())
        locked = json.loads((directory / "package-lock.json").read_text())
        self.assertTrue(manifest["private"])
        self.assertEqual(manifest["dependencies"], {"@anthropic-ai/claude-code": "2.1.318"})
        self.assertEqual(manifest["allowScripts"], {"@anthropic-ai/claude-code@2.1.318": True})
        packages = locked["packages"]
        self.assertEqual(packages[""]["dependencies"], manifest["dependencies"])
        wrapper = packages["node_modules/@anthropic-ai/claude-code"]
        self.assertTrue(wrapper["hasInstallScript"])
        self.assertEqual(wrapper["version"], "2.1.318")
        for platform in ("darwin-arm64", "darwin-x64", "linux-arm64", "linux-x64"):
            with self.subTest(platform=platform):
                name = f"@anthropic-ai/claude-code-{platform}"
                self.assertEqual(wrapper["optionalDependencies"][name], wrapper["version"])
                native = packages[f"node_modules/{name}"]
                self.assertTrue(native["optional"])
                self.assertEqual(native["version"], wrapper["version"])
                self.assertEqual(native["os"], [platform.split("-")[0]])
                self.assertEqual(native["cpu"], [platform.split("-")[1]])
                self.assertRegex(native["integrity"], r"^sha512-[A-Za-z0-9+/]{86}==$")
                self.assertTrue(native["resolved"].startswith("https://registry.npmjs.org/"))

    def test_ci_retains_only_existing_public_control_records(self):
        workflow = Path(__file__).resolve().parents[5] / ".github/workflows/ccr-integration.yml"
        upload = workflow.read_text().split("      - name: Retain sanitized result\n", 1)[1]
        section = upload.split("          path:", 1)[1].split("          if-no-files-found:", 1)[0]
        paths = {line.strip() for line in section.splitlines() if line.strip() not in ("", "|")}
        root = "~/ccr-integration-evidence"
        expected = {f"{root}/{name}" for name in (
            "success.json", "admission-policy.json", "cleanup.json", "*-dispatch-attempt.json", "*-continue-attempt.json",
            "failure-diagnostics.json", "failure-host-cpu-snapshot.json", "failure-cleanup.json", "failure-cleanup-expired.json")}
        expected.update(f"~/ccr-refusal-cleanup-evidence/{name}" for name in (
            "success.json", "admission-policy.json", "*-dispatch-attempt.json", "failure-diagnostics.json",
            "failure-cleanup.json", "failure-cleanup-expired.json", "cleanup.json"))
        self.assertEqual(paths, expected)
        self.assertIn("if: always()", upload)

    def test_native_cpu_probe_precedes_real_ccr_consumer_in_same_step(self):
        workflow = Path(__file__).resolve().parents[5] / ".github/workflows/ccr-integration.yml"
        step = workflow.read_text().split("      - name: Prove foreground lifecycle using real CLIs\n", 1)[1].split("      - name:", 1)[0]
        probe = "python3 -m unittest discover -s scripts/acceptance/provider_drivers/ccr/tests -t scripts -p test_cpu.py -k native_cpu_snapshot -v"
        consumer = "python3 scripts/acceptance/provider_drivers/ccr/fixture.py --output"
        refusal = "python3 scripts/acceptance/provider_drivers/ccr/fixture.py --refusal-cleanup --output"
        self.assertEqual(step.count(probe), 1)
        self.assertEqual(step.count(refusal), 1)
        self.assertLess(step.index(probe), step.index(consumer))
        self.assertLess(step.index(consumer), step.index(refusal))
        loader = unittest.TestLoader()
        loader.testNamePatterns = ["*native_cpu_snapshot*"]
        selected = loader.discover(
            str(Path(__file__).resolve().parent),
            pattern="test_cpu.py",
            top_level_dir=str(Path(__file__).resolve().parents[4]),
        )
        self.assertEqual(loader.errors, [])
        self.assertEqual(selected.countTestCases(), 1)


if __name__ == "__main__":
    unittest.main()
