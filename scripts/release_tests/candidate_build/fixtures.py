"""Committed candidate source and owned CLI invocation fixtures."""

from __future__ import annotations

from collections.abc import Callable
from dataclasses import dataclass
import json
import os
from pathlib import Path
import shutil
import sys
from typing import TypeVar
import unittest

from scripts.release_tests.release_fixture import FixtureTree
from scripts.release_tests.source_fixtures import COMMAND_TIMEOUT_SECONDS, git
from scripts.acceptance.processes.control.contracts import BoundedCommandError
from scripts.acceptance.processes.control.run import run_bounded_command
from scripts.acceptance.evidence.source import command
from scripts.acceptance.evidence.source import fingerprint_sources
from scripts.acceptance.testing.record_fixtures import array_at
from scripts.acceptance.testing.record_fixtures import object_at
from scripts.acceptance.evidence.source import MAX_OUTPUT
from scripts.acceptance.evidence.source import VerificationError
from scripts.release_verification.closure import UNRESOLVED_OWNERSHIP_CODES
from scripts.release_tests.candidate_build.doubles import FETCH_SCRIPT, FAKE_GO, FAKE_GORELEASER, FAKE_NPM, FAKE_NODE, _write_tool


REPOSITORY = Path(__file__).resolve().parents[3]


T = TypeVar("T")


VERSION = "0.1.37"


HARNESS_PATHS = (
    "scripts/release_verification/candidate_build/cli.py", "scripts/render-homebrew-formula.sh",
    ".goreleaser.yaml", ".github/workflows/ci.yml",
)


@dataclass(frozen=True)
class CliResult:
    """Exit code and the interleaved stdout and stderr of one finite builder run."""

    exit_code: int
    output: str


class CandidateFixture:
    """One committed harness repository plus the fake tools a build runs with."""

    def __init__(self, tree: FixtureTree):
        self.fixture_tree = tree
        self.root = tree.root
        root = self.root
        self.repository = root / "source"
        self.tools = root / "tools"
        (root / "home").mkdir()
        self._create_tools()
        self._create_repository()
        self.base = git(self.repository, "rev-parse", "HEAD~1", tree=self.fixture_tree)
        self.head = git(self.repository, "rev-parse", "HEAD", tree=self.fixture_tree)
        self.tree = git(self.repository, "rev-parse", "HEAD^{tree}", tree=self.fixture_tree)

    def _create_tools(self) -> None:
        _write_tool(self.tools / "goroot" / "bin" / "go", FAKE_GO, tool="go", depth=2)
        (self.tools / "bin").mkdir(parents=True)
        (self.tools / "bin" / "go").symlink_to(self.tools / "goroot" / "bin" / "go")
        for tool, body in (("goreleaser", FAKE_GORELEASER), ("npm", FAKE_NPM), ("node", FAKE_NODE)):
            _write_tool(self.tools / "bin" / tool, body, tool=tool, depth=1)
        (self.tools / "modes").mkdir()

    def _create_repository(self) -> None:
        self.repository.mkdir()
        git(self.repository, "init", "--quiet", "--initial-branch", "main", tree=self.fixture_tree)
        (self.repository / ".gitignore").write_text("/dist/\n/.release/\n__pycache__/\n")
        git(self.repository, "add", ".", tree=self.fixture_tree)
        git(self.repository, "commit", "--quiet", "-m", "base", tree=self.fixture_tree)
        # The source owner follows canonical imports across acceptance/release
        # packages; fixture repositories need that closure, not unrelated tests.
        harness = fingerprint_sources(REPOSITORY, HARNESS_PATHS)
        for record in array_at(harness, "files"):
            relative = object_at(record)["path"]
            if not isinstance(relative, str):
                raise AssertionError("candidate fixture source path is not text")
            source, target = REPOSITORY / relative, self.repository / relative
            target.parent.mkdir(parents=True, exist_ok=True)
            shutil.copy2(source, target)
        (self.repository / ".go-version").write_text("1.27.3\n")
        (self.repository / "go.sum").write_text("example.invalid/dependency v1.0.0 h1:fixture\n")
        (self.repository / "package.json").write_text(
            '{"name": "delegation-layer", "version": "%s"}\n' % VERSION)
        fetch = self.repository / "scripts" / "fetch-pueue-assets.sh"
        fetch.write_text(FETCH_SCRIPT)
        fetch.chmod(0o755)
        git(self.repository, "add", ".", tree=self.fixture_tree)
        git(self.repository, "commit", "--quiet", "-m", "head", tree=self.fixture_tree)

    def require_resolved(self, action: str) -> None:
        """Refuse ``action`` while a child that used this fixture has no proven closure."""
        if self.fixture_tree.unresolved is not None:
            raise RuntimeError(f"{action} refused: a child of {self.root} has no proven closure")

    def set_mode(self, tool: str, *modes: str) -> None:
        self.require_resolved("fixture mode change")
        path = self.tools / "modes" / tool
        path.unlink(missing_ok=True)
        if modes:
            path.write_text(" ".join(modes))

    def clear_modes(self) -> None:
        self.require_resolved("fixture mode reset")
        for path in (self.tools / "modes").iterdir():
            path.unlink()
        (self.tools / "environment.log").unlink(missing_ok=True)

    def environment(self, **extra: str) -> dict[str, str]:
        return {"PATH": os.pathsep.join([str(self.tools / "bin"), os.environ["PATH"]]), "HOME": str(self.root / "home"),
                **extra}

    def tool_environment_names(self) -> set[str]:
        log = self.tools / "environment.log"
        names: set[str] = set()
        for line in log.read_text().splitlines() if log.exists() else ():
            names.update(json.loads(line))
        return names

    def restore(self) -> None:
        self.require_resolved("fixture checkout restore")
        git(self.repository, "checkout", "--quiet", "--", ".", tree=self.fixture_tree)
        git(self.repository, "clean", "--quiet", "-fd", tree=self.fixture_tree)

    def builder(self, case: FixtureTree, *arguments: str,
                environment: dict[str, str] | None = None) -> CliResult:
        """Run the harness CLI as a bounded child; closure facts are recorded on both trees."""
        self.require_resolved("fixture builder launch")
        script = self.repository / "scripts/release_verification/candidate_build/cli.py"
        argv = ["sh", "-c", 'exec "$@" 2>&1', "sh", sys.executable, "-I", "-B", str(script), *arguments]
        try:
            result = run_bounded_command(argv, environment or self.environment(), max_output=MAX_OUTPUT,
                                         capture=True, timeout=COMMAND_TIMEOUT_SECONDS)
        except BoundedCommandError as error:
            failure = VerificationError(error.reason.value, "fixture-cli")
            self._observe(failure, case)
            raise failure from None
        if "--receipt" in arguments:
            self._observe_terminal_receipt(Path(arguments[arguments.index("--receipt") + 1]), case,
                                           stage="nested-builder")
        return CliResult(result.exit_code, result.output.decode("utf-8", errors="replace"))

    def _observe(self, failure: VerificationError, case: FixtureTree) -> None:
        for tree in (case, self.fixture_tree):
            tree.observe(failure)

    def _observe_terminal_receipt(self, path: Path, case: FixtureTree, *, stage: str) -> None:
        """A builder that retained a tree for unproven closure keeps its containing fixture too."""
        if not path.exists():
            return
        try:
            receipt = json.loads(path.read_text())
            code = (receipt.get("failure") or {}).get("code")
            dispositions = set(receipt["cleanup"]["dispositions"].values())
        except (OSError, ValueError, KeyError, AttributeError):
            code, dispositions = "command_capture_unavailable", set()
        if code in UNRESOLVED_OWNERSHIP_CODES:
            self._observe(VerificationError(code, stage), case)
        elif dispositions & {"retained", "failed"} and receipt.get("verdict") != "pass":
            self._observe(VerificationError("command_termination_failed", stage), case)

    def render(self, case: FixtureTree, tag: str, checksums: Path) -> bytes:
        """Run the fixture's canonical renderer over ``case``'s checksums; closure is recorded on both trees."""
        return case.observe_operation(lambda: command(
            {"commands": []}, "fixture-render",
            ["bash", str(self.repository / "scripts" / "render-homebrew-formula.sh"), tag, str(checksums)],
            {"PATH": self.environment()["PATH"]}, capture=True, timeout=COMMAND_TIMEOUT_SECONDS),
            dependencies=(self.fixture_tree,))

    def run_in_process(self, case: FixtureTree, build: Callable[[], T], receipt: Path) -> T:
        """Run the builder in this process; its failure and terminal receipt reach both trees as for the CLI."""
        self.require_resolved("fixture in-process build")
        try:
            return case.observe_operation(build, dependencies=(self.fixture_tree,))
        finally:
            self._observe_terminal_receipt(receipt, case, stage="in-process-builder")

    def build_arguments(self, scratch: Path, **overrides: str) -> list[str]:
        values = {
            "version": VERSION, "commit": self.head, "base-commit": self.base,
            "repository": "hishamkaram/delegation-layer", "work-dir": str(scratch / "work"),
            "output-dir": str(scratch / "payload"), "receipt": str(scratch / "receipt.json"),
            "goreleaser": str(self.tools / "bin" / "goreleaser"),
        }
        values.update(overrides)
        return ["build", *(item for key, value in values.items() for item in (f"--{key}", value))]


class FixtureCase(unittest.TestCase):
    """One fixture tree per class and one disposed case tree per test, both under FixtureTree."""

    fixture: CandidateFixture

    @classmethod
    def setUpClass(cls):
        tree = FixtureTree.open(prefix="candidate-build-fixture", label="candidate build fixture")
        cls.addClassCleanup(tree.dispose)
        cls.fixture = CandidateFixture(tree)

    def setUp(self):
        self.fixture.clear_modes()
        self.case = FixtureTree.open(self.fixture.root, prefix="candidate-build-case",
                                     label="candidate build case")
        self.addCleanup(self.case.dispose)
        self.scratch = self.case.root
        self.addCleanup(self.fixture.restore)

    def run_builder(self, *arguments: str, environment: dict[str, str] | None = None) -> CliResult:
        return self.fixture.builder(self.case, *arguments, environment=environment)

    def build(self, *, environment: dict[str, str] | None = None, **overrides: str) -> CliResult:
        return self.run_builder(*self.fixture.build_arguments(self.scratch, **overrides),
                                environment=environment)

    def receipt(self) -> dict:
        return json.loads((self.scratch / "receipt.json").read_text())

    def source_snapshot(self) -> tuple[str, str, str]:
        repository = self.fixture.repository
        owner = self.fixture.fixture_tree
        return (git(repository, "for-each-ref", tree=owner), git(repository, "tag", "--list", tree=owner),
                git(repository, "status", "--porcelain=v1", "--untracked-files=all", tree=owner))
