"""Event-specific Git comparison and fail-closed CLI results."""

from pathlib import Path
import os
import subprocess
import sys
import tempfile
import unittest
from unittest.mock import patch

from scripts.change_scope import cli as ci_scope, revisions
from scripts.change_scope.changes import ScopeError


class EventSelectionTests(unittest.TestCase):
    def test_manual_and_unrecognized_events_cannot_select_light(self):
        for event in ("workflow_dispatch", "unrecognized"):
            with self.subTest(event=event), patch.object(revisions, "git_output") as git:
                self.assertTrue(revisions.select_full(repository=Path.cwd(), event=event, base="", head=""))
                git.assert_not_called()

    def test_bad_commit_identity_and_git_failures_refuse(self):
        for base in ("", "HEAD", "0" * 40, "-unexpected", "a" * 39):
            with self.subTest(base=base), self.assertRaises(ScopeError):
                revisions.select_full(repository=Path.cwd(), event="push", base=base, head="b" * 40)
        for error in (OSError("no Git"), subprocess.TimeoutExpired(["git"], 30)):
            with self.subTest(error=error), patch.object(revisions.subprocess, "run", side_effect=error):
                with self.assertRaises(ScopeError):
                    revisions.git_output(Path.cwd(), arguments=("status",))


class GitRangeTests(unittest.TestCase):
    def setUp(self):
        directory = tempfile.TemporaryDirectory(prefix="delegate-ci-scope-")
        self.addCleanup(directory.cleanup)
        self.repository = Path(directory.name)
        self.environment = {
            **os.environ, "GIT_CONFIG_NOSYSTEM": "1", "GIT_CONFIG_GLOBAL": os.devnull,
            "GIT_AUTHOR_NAME": "CI Test", "GIT_AUTHOR_EMAIL": "ci@example.invalid",
            "GIT_COMMITTER_NAME": "CI Test", "GIT_COMMITTER_EMAIL": "ci@example.invalid",
        }
        self.git("init", "--quiet")
        self.write("README.md", "initial\n")
        self.base = self.commit()

    def git(self, *arguments):
        result = subprocess.run(["git", *arguments], cwd=self.repository, env=self.environment,
                                capture_output=True, text=True, check=False, timeout=15)
        self.assertEqual(result.returncode, 0, result.stderr)
        return result.stdout.strip()

    def write(self, path, text):
        target = self.repository / path
        target.parent.mkdir(parents=True, exist_ok=True)
        target.write_text(text)

    def commit(self):
        self.git("add", "--all")
        self.git("commit", "--quiet", "-m", "fixture")
        return self.git("rev-parse", "HEAD")

    def full(self, *, base=None, event="pull_request"):
        return revisions.select_full(repository=self.repository, event=event,
                                    base=self.base if base is None else base,
                                    head=self.git("rev-parse", "HEAD"))

    def test_content_only_push_and_pr_are_light_but_code_then_docs_is_full(self):
        self.write("docs/guide.md", "guide\n")
        self.commit()
        self.assertFalse(self.full())
        self.assertFalse(self.full(event="push"))
        self.write("implementation.go", "package main\n")
        self.commit()
        self.write("README.md", "latest commit is only docs\n")
        self.commit()
        self.assertTrue(self.full())
        self.assertTrue(self.full(event="push"))

    def test_merge_base_does_not_misclassify_changes_exclusive_to_newer_base(self):
        original = self.base
        self.git("checkout", "--quiet", "-b", "base-side")
        self.write("base-only.go", "package base\n")
        newer_base = self.commit()
        self.git("checkout", "--quiet", "--detach", original)
        self.write("docs/guide.md", "worker guide\n")
        self.commit()
        self.assertFalse(self.full(base=newer_base))

    def test_deletions_and_both_sides_of_rename_remain_in_scope(self):
        self.write("code.go", "package code\n")
        self.base = self.commit()
        (self.repository / "docs").mkdir()
        self.git("mv", "code.go", "docs/disguised.md")
        self.commit()
        self.assertTrue(self.full())
        self.base = self.git("rev-parse", "HEAD")
        self.git("mv", "docs/disguised.md", "docs/renamed.md")
        self.commit()
        self.assertFalse(self.full())
        self.base = self.git("rev-parse", "HEAD")
        self.git("rm", "docs/renamed.md")
        self.commit()
        self.assertFalse(self.full())

    def test_executable_and_symlink_changes_cannot_be_content_only(self):
        self.git("update-index", "--chmod=+x", "README.md")
        self.git("commit", "--quiet", "-m", "mode change")
        self.assertTrue(self.full())
        if not hasattr(os, "symlink"):
            return
        self.write("docs/guide.md", "guide\n")
        self.base = self.commit()
        (self.repository / "docs/guide.md").unlink()
        try:
            (self.repository / "docs/guide.md").symlink_to("../README.md")
        except OSError as error:
            self.skipTest(f"native symlink creation unavailable: {error}")
        self.commit()
        self.assertTrue(self.full())

    def test_missing_history_fails_and_cli_never_emits_a_safe_flag(self):
        output = self.repository / "scope-output"
        script = Path(ci_scope.__file__).resolve()
        result = subprocess.run(
            [sys.executable, str(script), "--event", "push", "--base", "f" * 40,
             "--head", self.base, "--repository", str(self.repository), "--output", str(output)],
            env=self.environment, capture_output=True, text=True, check=False, timeout=15)
        self.assertEqual(result.returncode, 1, result.stdout)
        self.assertIn("CI scope selection failed", result.stderr)
        self.assertFalse(output.exists())

    def test_cli_manual_outputs_full_and_content_push_outputs_light(self):
        self.write("docs/guide.md", "guide\n")
        head = self.commit()
        script = Path(ci_scope.__file__).resolve()
        for event, expected in (("workflow_dispatch", "true"), ("push", "false")):
            with self.subTest(event=event):
                output = self.repository / f"scope-{event}"
                result = subprocess.run(
                    [sys.executable, str(script), "--event", event, "--base", self.base,
                     "--head", head, "--repository", str(self.repository), "--output", str(output)],
                    env=self.environment, capture_output=True, text=True, check=False, timeout=15)
                self.assertEqual(result.returncode, 0, result.stderr)
                self.assertEqual(output.read_text(), f"full={expected}\n")


if __name__ == "__main__":
    unittest.main()
