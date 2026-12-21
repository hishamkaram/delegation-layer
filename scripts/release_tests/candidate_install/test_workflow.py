"""Install channels consume the actual producer artifact without rebuilding."""

import re
import unittest

from scripts.release_verification.publication import jobs as preflight
from scripts.release_tests.workflow import WORKFLOW, job_text, steps
from scripts.release_tests.candidate_build.protocol import SOURCE_COMMIT, UPLOAD_ACTION, EXISTING_JOBS, SETUP_ACTIONS, FORBIDDEN


class CandidateInstallWorkflowTests(unittest.TestCase):
    def setUp(self):
        self.source = WORKFLOW.read_text()
        self.producer = job_text(self.source, "development-candidate")
        self.job = job_text(self.source, "development-candidate-install")
        self.steps = steps(self.job)

    def test_producer_exposes_the_immutable_artifact_id_without_an_external_locator(self):
        self.assertIn("    outputs:\n      artifact-id: ${{ steps.candidate.outputs.artifact-id }}\n",
                      self.producer)
        self.assertNotIn("candidate-locator", self.producer)

    def test_no_gate_depends_on_the_candidate_jobs(self):
        for name in (*EXISTING_JOBS, "development-candidate"):
            with self.subTest(job=name):
                header = job_text(self.source, name).split("    steps:", 1)[0]
                self.assertNotIn("needs: development-candidate", header)

    def test_installs_follow_every_distribution_build(self):
        self.assertIn("    needs: development-candidate\n", self.job)
        condition = " ".join(self.job.split("    runs-on:", 1)[0].split("    if:", 1)[1].split())
        for requirement in ("github.event_name == 'workflow_dispatch'", "inputs.build_candidate",
                            "github.ref_type == 'branch'", "github.event_name == 'pull_request'",
                            "github.event_name == 'push'"):
            self.assertIn(requirement, condition)
        self.assertNotIn("always()", condition)
        self.assertIn("github.event.pull_request.head.repo.full_name == github.repository", condition)

    def test_matrix_is_the_two_hosts_by_three_channels_and_fails_independently(self):
        strategy = self.job.split("    strategy:\n", 1)[1].split("    steps:", 1)[0]
        self.assertEqual(strategy, (
            "      fail-fast: false\n"
            "      matrix:\n"
            "        os: [ubuntu-24.04, macos-latest]\n"
            "        channel: [shell, npm, homebrew]\n"
            "        include:\n"
            "          - os: ubuntu-24.04\n            host_os: Linux\n            host_arch: amd64\n"
            "          - os: macos-latest\n            host_os: Darwin\n            host_arch: arm64\n"))
        self.assertIn("    runs-on: ${{ matrix.os }}\n", self.job)

    def test_publication_preflight_matches_fixed_checks_and_expanded_install_names(self):
        fixed = tuple(re.findall(r"^    name: (.+)$", job_text(self.source, job), re.M)[0]
                      for job in ("gate-linux", "gate-macos", "skill-package-linux", "skill-package-macos"))
        self.assertEqual(preflight.CHECK_JOBS, fixed)
        self.assertIn("name: Distribution build\n", self.producer)
        self.assertEqual(preflight.PRODUCER_JOB, "Distribution build")
        self.assertIn("name: Distribution install (${{ matrix.os }}, ${{ matrix.channel }})\n", self.job)
        hosts = re.findall(r"^        os: \[(.+)\]$", self.job, re.M)[0].split(", ")
        channels = re.findall(r"^        channel: \[(.+)\]$", self.job, re.M)[0].split(", ")
        expected = {
            "Distribution install (ubuntu-24.04, shell)",
            "Distribution install (ubuntu-24.04, npm)",
            "Distribution install (ubuntu-24.04, homebrew)",
            "Distribution install (macos-latest, shell)",
            "Distribution install (macos-latest, npm)",
            "Distribution install (macos-latest, homebrew)",
        }
        self.assertEqual({f"Distribution install ({host}, {channel})" for host in hosts for channel in channels},
                         expected)
        self.assertEqual(set(preflight.INSTALL_JOBS), expected)
        self.assertEqual(len(preflight.INSTALL_JOBS), len(expected))

    def test_job_is_read_only_with_the_token_scoped_to_the_proof_step(self):
        self.assertRegex(self.job, r"    permissions:\n      contents: read\n"
                                  r"      actions: read(?: #[^\n]*)?\n    strategy:")
        for forbidden in FORBIDDEN:
            if forbidden != "GITHUB_TOKEN":
                self.assertNotIn(forbidden, self.job)
        self.assertNotIn("GITHUB_TOKEN", self.job)
        proof = self.steps["Prove the candidate install through the channel"]
        self.assertEqual(self.job.count("github.token"), 1)
        self.assertEqual(self.job.count("GH_TOKEN"), 1)
        self.assertIn("          GH_TOKEN: ${{ github.token }}\n", proof)
        self.assertNotIn("DELEGATE_TOOL_DOWNLOAD_TOKEN", self.job)

    def test_checkout_is_the_built_source_commit_without_credentials(self):
        checkout = self.steps["Checkout the source commit the candidate was built from"]
        for setting in (f"ref: {SOURCE_COMMIT}", "fetch-depth: 0", "persist-credentials: false"):
            self.assertIn(setting, checkout)
        for action in SETUP_ACTIONS:
            self.assertIn(f"uses: {action}\n", self.job)
        self.assertIn("python-version: '3.12'", self.job)
        self.assertIn("node-version: '22.x'", self.job)
        for tool in ("setup-go", "make tools"):
            self.assertNotIn(tool, self.job)

    def test_installs_select_the_exact_producer_artifact_id_without_rebuilding(self):
        proof = self.steps["Prove the candidate install through the channel"]
        self.assertIn("ARTIFACT_ID: ${{ needs.development-candidate.outputs.artifact-id }}", proof)
        self.assertIn("BOOTSTRAP_CPU_GUARD: ${{ matrix.host_os == 'Darwin' && 'false' || 'true' }}", proof)
        for argument in ('--artifact-id "${ARTIFACT_ID}"', '--channel "${CHANNEL}"',
                         '--output-dir "${RUNNER_TEMP}/candidate-install-proof"', "--github-auth environment",
                         '--bootstrap-cpu-guard "${BOOTSTRAP_CPU_GUARD}"'):
            self.assertIn(argument, proof)
        self.assertNotIn("--memory-guard", self.job)
        self.assertNotIn("candidate-locator", self.job)
        self.assertNotIn("build_development_candidate", self.job)
        self.assertNotIn("scripts/release_verification/candidate_build/cli.py", self.job)

    def test_native_platform_is_checked_before_any_install_work(self):
        names = list(self.steps)
        check = self.steps["Require the intended native platform"]
        self.assertIn("EXPECTED_OS: ${{ matrix.host_os }}", check)
        self.assertIn("EXPECTED_ARCH: ${{ matrix.host_arch }}", check)
        self.assertIn("from scripts.release_verification.host import platform_identity", check)
        self.assertLess(names.index("Require the intended native platform"),
                        names.index("Prove the candidate install through the channel"))

    def test_only_the_linux_homebrew_leg_exposes_the_preinstalled_brew(self):
        expose = self.steps["Expose the preinstalled Linux Homebrew"]
        self.assertIn("if: ${{ matrix.host_os == 'Linux' && matrix.channel == 'homebrew' }}", expose)
        self.assertIn("/home/linuxbrew/.linuxbrew/bin", expose)
        self.assertIn('test -x "${brew_bin}/brew"', expose)
        self.assertEqual(self.job.count("GITHUB_PATH"), 1)
        names = list(self.steps)
        self.assertLess(names.index("Expose the preinstalled Linux Homebrew"),
                        names.index("Prove the candidate install through the channel"))

    def test_only_the_actual_install_result_is_uploaded_under_a_unique_name(self):
        uploads = [name for name, block in self.steps.items() if "upload-artifact" in block]
        self.assertEqual(uploads, ["Retain the install proof evidence"])
        upload = self.steps[uploads[0]]
        self.assertIn(f"uses: {UPLOAD_ACTION}\n", upload)
        self.assertIn("if: always()", upload)
        self.assertIn("name: candidate-install-${{ matrix.os }}-${{ matrix.channel }}-"
                      "${{ github.run_id }}-${{ github.run_attempt }}\n", upload)
        paths = upload.split("path: |\n", 1)[1].split("          if-no-files-found", 1)[0].split("\n")
        self.assertEqual([path.strip() for path in paths if path.strip()],
                         [f"${{{{ runner.temp }}}}/candidate-install-proof/{name}"
                          for name in ("receipt.json",)])
        for setting in ("overwrite: false", "retention-days: 90"):
            self.assertIn(setting, upload)


if __name__ == "__main__":
    unittest.main()
