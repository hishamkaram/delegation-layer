"""Tool download credentials are scoped to the intended workflow steps."""

import unittest

from scripts.release_tests.workflow import WORKFLOW, job_text, steps


class InstallerDownloadTokenWorkflowTests(unittest.TestCase):
    def test_ci_token_is_scoped_to_only_the_named_installer_steps(self):
        source = WORKFLOW.read_text()
        upgrade = "Prove released scheduler upgrades through delegate CLI"
        chain = "Prove consecutive upgrades with legacy inspection journals"
        expected = {"checks-linux": {"Install tools", "Install pinned supervisor test binaries"},
                    "checks-macos": {"Install platform tools", "Install pinned supervisor test binaries"},
                    "app-race-macos": {"Install platform tools", "Install pinned supervisor test binaries"},
                    "acceptance-macos": {"Install platform tools", "Install pinned supervisor test binaries", upgrade, chain},
                    "acceptance-linux": {"Install tools", "Install pinned supervisor test binaries", upgrade, chain},
                    "independent-startup-component": {"Install pinned repository tools"},
                    "remote-ssh": {"Install pinned SSH Go tools", "Install pinned SSH supervisor"},
                    "nested-survival": {"Install pinned tools and supervisor"},
                    "development-candidate": {"Install pinned tools"}}
        self.assertEqual(source.count("DELEGATE_TOOL_DOWNLOAD_TOKEN"), sum(len(names) for names in expected.values()))
        workflow_header = source.split("jobs:\n", 1)[0]
        self.assertNotIn("DELEGATE_TOOL_DOWNLOAD_TOKEN", workflow_header)
        self.assertNotIn("github.token", workflow_header)
        for job, names in expected.items():
            content = job_text(source, job)
            header = content.split("    steps:", 1)[0]
            self.assertNotIn("DELEGATE_TOOL_DOWNLOAD_TOKEN", header)
            self.assertNotIn("github.token", header)
            blocks = steps(content)
            actual = {name for name, block in blocks.items() if "DELEGATE_TOOL_DOWNLOAD_TOKEN" in block}
            self.assertEqual(actual, names)
            self.assertEqual(content.count("DELEGATE_TOOL_DOWNLOAD_TOKEN"), len(names))
            for name in names:
                self.assertIn("          DELEGATE_TOOL_DOWNLOAD_TOKEN: ${{ github.token }}\n", blocks[name])
            for name, block in blocks.items():
                if name not in names:
                    self.assertNotIn("DELEGATE_TOOL_DOWNLOAD_TOKEN", block)
                    self.assertNotIn("github.token", block)
            if job in ("acceptance-linux", "acceptance-macos"):
                self.assertRegex(blocks[upgrade], r"(?m)^        run: make acceptance-scheduler-upgrade$")
                self.assertRegex(blocks[chain], r"(?m)^        run: make acceptance-upgrade-chain$")

    def test_ccr_token_does_not_reach_provider_postinstall_or_proofs(self):
        source = WORKFLOW.with_name("ccr-integration.yml").read_text()
        content = job_text(source, "foreground")
        blocks = steps(content)
        provider = blocks["Install locked Claude Code"]
        install = blocks["Install pinned supervisor test binaries"]
        self.assertEqual(source.count("DELEGATE_TOOL_DOWNLOAD_TOKEN"), 1)
        self.assertEqual(content.count("DELEGATE_TOOL_DOWNLOAD_TOKEN"), 1)
        self.assertEqual(content.count("github.token"), 1)
        self.assertNotIn("DELEGATE_TOOL_DOWNLOAD_TOKEN", content.split("    steps:", 1)[0])
        self.assertIn("          DELEGATE_TOOL_DOWNLOAD_TOKEN: ${{ github.token }}\n", install)
        self.assertRegex(install, r"(?m)^        run: \./scripts/pueue_assets/install\.sh$")
        self.assertIn("npm ci", provider)
        self.assertIn("--ignore-scripts=false", provider)
        self.assertLess(content.index("- name: Install pinned supervisor test binaries"),
                        content.index("- name: Install locked Claude Code"))
        for name, block in blocks.items():
            if name != "Install pinned supervisor test binaries":
                self.assertNotIn("DELEGATE_TOOL_DOWNLOAD_TOKEN", block)
                self.assertNotIn("github.token", block)


if __name__ == "__main__":
    unittest.main()
