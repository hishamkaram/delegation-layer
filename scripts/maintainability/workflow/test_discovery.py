"""Standard Python discovery and make check wiring."""

import os
from pathlib import Path
import re
import shlex
import shutil
import unittest

from scripts.acceptance.processes.control.run import run_bounded_command
from scripts.release_tests.release_fixture import FixtureTree


REPOSITORY = Path(__file__).resolve().parents[3]
# The one run of every Python test; standard unittest discovery owns which files it selects.
PYTHON_TESTS = "python3 scripts/parallel_tests/cli.py"
VALIDATORS = ("python3 scripts/maintainability/skills/cli.py", "python3 scripts/maintainability/ownership/cli.py")
TEST_COMMAND = re.compile(r"-m\s+unittest\b|parallel_tests/cli\.py")
RAN_MODULE = re.compile(r"^test_selected \(scripts\.(\S+)\.Selected\.test_selected\) \.\.\. ok$", re.MULTILINE)
SELECTED_STUB = "import unittest\n\n\nclass Selected(unittest.TestCase):\n    def test_selected(self):\n" \
                "        pass\n"


def make_dry_run(tree: FixtureTree, makefile: str, target: str) -> list[str]:
    """The commands Make itself expands for ``target`` over ``makefile``; a dry run starts only sub-makes."""
    (tree.root / "Makefile").write_text(makefile, encoding="utf-8")
    env = {"PATH": os.environ["PATH"], "HOME": str(tree.root), "LC_ALL": "C"}
    result = tree.observe_operation(lambda: run_bounded_command(
        ["make", "--no-print-directory", "-n", target], env, max_output=1 << 16, capture=True, timeout=60,
        cwd=tree.root))
    if result.exit_code:
        raise AssertionError(f"make -n {target} exited {result.exit_code}")
    return result.output.decode("utf-8").splitlines()


def replace_once(text: str, old: str, new: str) -> str:
    """One mutation at one anchor; an absent or repeated anchor is a broken control, not a refusal."""
    if text.count(old) != 1:
        raise AssertionError(f"mutation anchor occurs {text.count(old)} times: {old!r}")
    return text.replace(old, new)


def python_test_commands(lines: list[str]) -> list[str]:
    return [line for line in lines if TEST_COMMAND.search(line)]


def selected_test_files(tree: FixtureTree, layout: Path, extra: tuple[str, ...] = ()) -> list[str]:
    """Run the real command over a mirror of ``layout``; return each file it ran, relative to it.

    Every package marker becomes an empty marker and every ``test_*.py`` file, plus each
    ``extra`` path, becomes a one-test stub, so the real loader alone decides what runs.
    The mirror is refused once a real package customizes selection through ``load_tests``.
    """
    mirror = tree.root / "scripts"
    for marker in layout.rglob("__init__.py"):
        if "load_tests" in marker.read_text(encoding="utf-8"):
            raise AssertionError(f"{marker} customizes discovery; the mirror cannot reproduce it")
        (mirror / marker.relative_to(layout)).parent.mkdir(parents=True, exist_ok=True)
        (mirror / marker.relative_to(layout)).touch()
    for relative in [*(path.relative_to(layout) for path in layout.rglob("test_*.py")), *map(Path, extra)]:
        (mirror / relative).parent.mkdir(parents=True, exist_ok=True)
        (mirror / relative).write_text(SELECTED_STUB, encoding="utf-8")
    for source in (layout / "parallel_tests").glob("*.py"):
        shutil.copy(source, mirror / "parallel_tests" / source.name)
    env = {"PATH": os.environ["PATH"], "HOME": str(tree.root), "LC_ALL": "C", "PYTHONDONTWRITEBYTECODE": "1"}
    result = tree.observe_operation(lambda: run_bounded_command(
        shlex.split(PYTHON_TESTS), env, max_output=1 << 20, capture=True, timeout=600, cwd=tree.root))
    if result.exit_code:
        raise AssertionError(f"the Python tests of the mirror exited {result.exit_code}")
    return [module.replace(".", "/") + ".py" for module in RAN_MODULE.findall(result.output.decode("utf-8"))]


class PythonGateContractTests(unittest.TestCase):
    """``make check`` runs every Python test exactly once, through the one command."""

    def tree(self) -> FixtureTree:
        tree = FixtureTree.open(prefix="python-gate-contract", label="python gate contract tree")
        self.addCleanup(tree.dispose)
        return tree

    def test_check_runs_every_python_test_once_and_the_validators_without_scoped_tests(self):
        makefile = (REPOSITORY / "Makefile").read_text(encoding="utf-8")
        check = make_dry_run(self.tree(), makefile, "check")
        self.assertEqual(python_test_commands(check), [PYTHON_TESTS])
        self.assertEqual([line for line in check if line in VALIDATORS], list(VALIDATORS))
        self.assertEqual(make_dry_run(self.tree(), makefile, "test-python"), [PYTHON_TESTS])

    def test_check_wiring_refuses_an_omitted_duplicated_scoped_or_narrowed_discovery(self):
        makefile = (REPOSITORY / "Makefile").read_text(encoding="utf-8")
        gate = "\t$(MAKE) test-python\n"
        validator = "\t$(VERIFY_SKILLS)\n\t$(MAKE) verify-diagram-checksums\n"
        refused = {
            "omitted": (replace_once(makefile, gate, ""), []),
            "duplicated": (replace_once(makefile, gate, gate * 2), [PYTHON_TESTS] * 2),
            "scoped beside it": (replace_once(makefile, gate, gate + "\t$(MAKE) test-evidence-tools\n"), None),
            "validator bundle": (replace_once(makefile, validator, validator.replace(
                "$(VERIFY_SKILLS)", "$(MAKE) verify-skills")), None),
            "narrowed": (replace_once(makefile, PYTHON_TESTS, "python3 -m unittest discover -s scripts/release_tests"),
                         None),
        }
        for name, (mutated, expected) in refused.items():
            with self.subTest(mutation=name):
                commands = python_test_commands(make_dry_run(self.tree(), mutated, "check"))
                self.assertNotEqual(commands, [PYTHON_TESTS])
                if expected is not None:
                    self.assertEqual(commands, expected)

    def test_standard_discovery_selects_every_test_file_once_including_new_modules(self):
        layout = REPOSITORY / "scripts"
        future = ("test_future_gate_module.py", "acceptance/testing/tests/test_future_gate_module.py",
                  "acceptance/native/tests/test_future_gate_module.py")
        hidden = "unpackaged_fixtures/test_hidden_gate_module.py"
        selected = selected_test_files(self.tree(), layout, (*future, hidden))
        on_disk = sorted(path.relative_to(layout).as_posix() for path in layout.rglob("test_*.py"))
        self.assertEqual(len(selected), len(set(selected)), "a test file was selected more than once")
        self.assertEqual(sorted(set(selected) - {hidden}), sorted([*on_disk, *future]))
        self.assertNotIn(hidden, selected, "a test file outside any package is never discovered")


if __name__ == "__main__":
    unittest.main()
