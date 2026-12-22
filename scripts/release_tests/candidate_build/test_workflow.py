"""Distribution builds preserve the selected source, permissions and artifacts."""

import re
import unittest

from scripts.release_tests.workflow import WORKFLOW, job_text, steps
from scripts.release_tests.candidate_build.protocol import SOURCE_COMMIT, UPLOAD_ACTION, FORBIDDEN


class CandidateWorkflowTests(unittest.TestCase):
    def setUp(self):
        self.source = WORKFLOW.read_text()
        self.job = job_text(self.source, "development-candidate")
        self.steps = steps(self.job)

    def test_required_jobs_keep_fixed_names_and_native_jobs_select_before_allocation(self):
        names = {"skill-package-linux": "Agent skill package (ubuntu-24.04)",
                 "skill-package-macos": "Agent skill package (macos-15)",
                 "gate-linux": "Gate (Linux ubuntu-24.04)",
                 "gate-macos": "Gate (macOS macos-15)"}
        for job, name in names.items():
            with self.subTest(job=job):
                header = job_text(self.source, job).split("    steps:", 1)[0]
                self.assertIn(f"name: {name}\n", header)
                self.assertNotIn("matrix", header)
                self.assertNotIn("candidate", header)
        for job in ("skill-package-macos", "checks-macos", "acceptance-macos", "app-race-macos"):
            header = job_text(self.source, job).split("    steps:", 1)[0]
            self.assertIn("needs: changes", header)
            self.assertIn("needs.changes.outputs.full == 'true'", header)
        for family in ("checks", "acceptance"):
            self.assertIn("runs-on: ubuntu-24.04", job_text(self.source, f"{family}-linux"))
        for family in ("checks", "acceptance", "app-race"):
            self.assertIn("runs-on: macos-latest", job_text(self.source, f"{family}-macos"))

    def test_dispatch_inputs_default_to_no_candidate(self):
        dispatch = self.source.split("  workflow_dispatch:\n", 1)[1].split("\npermissions:", 1)[0]
        for name in ("build_candidate", "candidate_version", "candidate_base_commit"):
            self.assertIn(f"      {name}:\n", dispatch)
        for name in ("build_candidate",):
            self.assertRegex(dispatch, rf"{name}:\n(?:        .*\n)*?        default: false\n(?:        .*\n)*?        type: boolean\n")
        self.assertIn("  push:\n    branches: [\"main\"]", self.source)

    def test_each_node_version_has_one_package_check_per_host(self):
        for name in ("skill-package-linux", "skill-package-macos"):
            package = job_text(self.source, name)
            self.assertIn("node-version: '18.x'", package)
            self.assertNotIn("node-version: '22.x'", package)
            self.assertEqual(package.count("run: make skill-package-check"), 1)
        for name, tool_target, check_target in (("checks-linux", "tools", "check"),
                                                 ("checks-macos", "tools-go tools-node", "check-platform-macos-base"),
                                                 ("app-race-macos", "tools-go tools-node", "test-race-macos-app")):
            with self.subTest(job=name):
                gate = job_text(self.source, name)
                self.assertIn("node-version: '22.x'", gate)
                self.assertEqual(re.findall(r"^        run: make (tools[^\n]*)$", gate, re.M), [tool_target])
                targets = [check_target, "check-docs"] if name == "checks-linux" else [check_target]
                self.assertEqual(re.findall(r"^        run: make ((?:check|test-race)[^\n]*)$", gate, re.M), targets)

    def test_shared_analysis_is_required_by_linux_without_a_duplicate_workflow(self):
        linux = job_text(self.source, "checks-linux")
        macos = job_text(self.source, "checks-macos")
        self.assertEqual(linux.count("run: make check\n"), 1)
        self.assertNotIn("continue-on-error", linux)
        self.assertIn("run: make check-platform-macos-base\n", macos)
        self.assertFalse(WORKFLOW.with_name("static-diagnostics.yml").exists())

    def test_native_unit_gates_have_supervisor_and_control_owner_prerequisites(self):
        for name, target in (("checks-linux", "check"), ("checks-macos", "check-platform-macos-base"),
                             ("app-race-macos", "test-race-macos-app")):
            with self.subTest(job=name):
                native_steps = list(steps(job_text(self.source, name)).values())
                install = next(index for index, step in enumerate(native_steps)
                               if "run: ./scripts/pueue_assets/install.sh\n" in step)
                build = next(index for index, step in enumerate(native_steps)
                             if "go build -buildvcs=false -o bin/test-supervisor/delegate-run ./cmd/delegate-run" in step)
                gate = next(index for index, step in enumerate(native_steps)
                            if f"run: make {target}\n" in step)
                self.assertLess(install, build)
                self.assertLess(build, gate)
                for variable, executable in (("DELEGATE_TEST_PUEUE", "pueue"),
                                             ("DELEGATE_TEST_PUEUED", "pueued"),
                                             ("DELEGATE_REPAIR_EDITOR_OWNER", "delegate-run")):
                    self.assertIn(f"{variable}: ${{{{ github.workspace }}}}/bin/test-supervisor/{executable}",
                                  native_steps[gate])

    def test_ci_and_ccr_checkouts_do_not_persist_credentials(self):
        for workflow in (WORKFLOW, WORKFLOW.with_name("ccr-integration.yml")):
            with self.subTest(workflow=workflow.name):
                checkouts = [block for block in workflow.read_text().split("\n      - ")
                             if re.search(r"(?m)^(?:        )?uses: actions/checkout@", block)]
                self.assertTrue(checkouts, "workflow must contain a checkout")
                for checkout in checkouts:
                    self.assertRegex(checkout, r"(?m)^          persist-credentials: false$")

    def test_full_pr_or_main_and_explicit_manual_candidate_build_the_distribution(self):
        condition = " ".join(self.job.split("    runs-on:", 1)[0].split())
        for requirement in ("github.event_name == 'workflow_dispatch'", "inputs.build_candidate",
                            "github.ref_type == 'branch'"):
            self.assertIn(requirement, condition)
        self.assertIn("github.event_name == 'pull_request'", condition)
        self.assertIn("github.event.pull_request.head.repo.full_name == github.repository", condition)
        self.assertIn("github.event_name == 'push'", condition)
        self.assertNotIn("github.ref != 'refs/heads/main'", condition)
        self.assertIn("needs: changes", self.job)
        self.assertIn("needs.changes.outputs.full == 'true'", condition)

    def test_job_is_read_only_and_never_publishes_or_tags(self):
        self.assertIn("    permissions:\n      contents: read\n", self.job)
        for forbidden in FORBIDDEN:
            self.assertNotIn(forbidden, self.job)
        checkout = self.steps["Checkout repository"]
        self.assertIn("persist-credentials: false", checkout)
        self.assertIn("fetch-depth: 0", checkout)
        self.assertIn(f"ref: {SOURCE_COMMIT}", checkout)

    def test_build_step_passes_exact_expectations_and_no_credentials(self):
        build = self.steps["Build the candidate from the clean committed checkout"]
        for argument in ('--version "${candidate_version}"', '--commit "${CANDIDATE_COMMIT}"',
                         '--base-commit "${CANDIDATE_BASE_COMMIT:-$CANDIDATE_COMMIT}"', '--repository "${GITHUB_REPOSITORY}"',
                         '--goreleaser "${GITHUB_WORKSPACE}/bin/goreleaser"'):
            self.assertIn(argument, build)
        self.assertIn("scripts/release_verification/candidate_build/cli.py build", build)
        self.assertEqual(re.findall(r"^          (\w+): ", build.split("env:", 1)[1].split("run:", 1)[0], re.M),
                         ["CANDIDATE_VERSION", "CANDIDATE_BASE_COMMIT", "CANDIDATE_COMMIT"])
        self.assertIn(f"CANDIDATE_COMMIT: {SOURCE_COMMIT}", build)
        self.assertLess(self.job.index("make tools"), self.job.index("make tool-versions"))
        self.assertLess(self.job.index("make tool-versions"), self.job.index("scripts/release_verification/candidate_build/cli.py build"))

    def test_download_token_is_only_on_the_candidate_installer_step(self):
        install = self.steps["Install pinned tools"]
        self.assertEqual(self.job.count("DELEGATE_TOOL_DOWNLOAD_TOKEN"), 1)
        self.assertEqual(self.job.count("github.token"), 1)
        self.assertIn("          DELEGATE_TOOL_DOWNLOAD_TOKEN: ${{ github.token }}\n", install)
        self.assertIn("        run: make tools\n", install)
        for name, block in self.steps.items():
            if name != "Install pinned tools":
                self.assertNotIn("DELEGATE_TOOL_DOWNLOAD_TOKEN", block)
                self.assertNotIn("github.token", block)

    def test_primary_artifact_is_immutable_and_holds_only_the_payload(self):
        upload = self.steps["Upload the immutable candidate payload"]
        self.assertIn(f"uses: {UPLOAD_ACTION}", upload)
        for setting in ("overwrite: false", "if-no-files-found: error", "retention-days: 90",
                        "path: ${{ runner.temp }}/candidate-payload/",
                        "name: development-candidate-${{ github.run_id }}-${{ github.run_attempt }}"):
            self.assertIn(setting, upload)

    def test_every_upload_is_pinned_and_none_overwrites(self):
        uploads = [block for block in self.steps.values() if "upload-artifact" in block]
        self.assertEqual(len(uploads), 2)
        for block in uploads:
            self.assertIn(f"uses: {UPLOAD_ACTION}\n", block)
            self.assertIn("overwrite: false", block)
            self.assertIn("retention-days: 90", block)
        receipt = self.steps["Retain the sanitized build receipt"]
        self.assertIn("if: always()", receipt)


if __name__ == "__main__":
    unittest.main()
