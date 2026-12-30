"""Declare canonical owners, protected calls and the exact governed source inventory."""

from pathlib import Path


SCRIPT_DIRECTORY = Path(__file__).resolve().parents[2]
OWNER_REFERENCE = "shared-lifecycle-owner"
PACKAGE_DIRECTORY = SCRIPT_DIRECTORY / "acceptance"
DIRECTORY_OWNER = (PACKAGE_DIRECTORY / "directories" / "operations.py").resolve()
DIRECTORY_JOURNAL = (PACKAGE_DIRECTORY / "directories" / "journal.py").resolve()
PROCESS_OWNER = (PACKAGE_DIRECTORY / "processes" / "operations.py").resolve()
CONTROL_OWNER = (PACKAGE_DIRECTORY / "processes" / "control" / "run.py").resolve()
STIMULUS_OWNER = (SCRIPT_DIRECTORY.parent / "internal" / "lifetime" / "testsupport" / "interruption.py").resolve()
TEST_RUNNER_OWNER = (SCRIPT_DIRECTORY / "parallel_tests" / "execution.py").resolve()
DIRECTORY_REMOVAL_FILES = frozenset({DIRECTORY_OWNER, DIRECTORY_JOURNAL})
OWNER_MODULES = frozenset({
    "scripts.acceptance.directories.operations",
    "scripts.acceptance.processes.operations",
})
PROCESS_LIFECYCLE_TYPES = frozenset({"Process", "Processes", "OwnedProcess", "ProcessBook"})
DIRECTORY_LIFECYCLE_TYPES = frozenset({"DirectoryOwner", "OwnedDirectory"})
PROCESS_FACTORY_MODULE = "functools"
PROCESS_FACTORY_NAME = "partial"

# Only the identity-pinned fixture capture primitive may directly start its
# controlled subprocess. Acceptance entrypoints use the shared process owner.
DIRECT_FIXTURE_SUBPROCESS_FILES = frozenset({
    (PACKAGE_DIRECTORY / "private_cli" / "capture.py").resolve(),
})

# Release fixture tests outside the acceptance package whose children must also
# run through the shared process owner. Listed exactly; a missing file fails.
GOVERNED_TEST_FILES = ("release_tests/homebrew/test_render.py",)

DIRECTORY_REMOVAL_REFERENCES = frozenset({
    ("shutil", "rmtree"),
    ("shutil", "removedirs"),
    ("os", "rmdir"),
    ("os", "removedirs"),
})
SUBPROCESS_APIS = frozenset({
    "Popen",
    "call",
    "check_call",
    "check_output",
    "run",
})
CONTROLLED_MODULES = frozenset({
    "os",
    "signal",
    "shutil",
    "subprocess",
    PROCESS_FACTORY_MODULE,
    *OWNER_MODULES,
})
SIGNAL_OPERATIONS = frozenset({
    ("os", "kill"), ("os", "killpg"), ("os", "setpgid"), ("os", "setpgrp"), ("os", "setsid"),
    ("signal", "raise_signal"), ("signal", "pthread_kill"), ("signal", "pidfd_send_signal"),
    ("signal", "alarm"), ("signal", "setitimer"),
})
SIGNAL_METHODS = frozenset({"kill", "send_signal", "terminate"})
CONTROLLED_OWNER_REFERENCES = frozenset({
    "DirectoryOwner",
    "Processes",
    "remove_owned_directory",
})
CONTROLLED_DIRECT_NAMES = frozenset({
    "rmdir",
    "rmtree",
    "removedirs",
    *CONTROLLED_OWNER_REFERENCES,
})


def production_paths() -> tuple[Path, ...]:
    package = SCRIPT_DIRECTORY / "acceptance"
    paths = {package / "__init__.py"}
    paths.update(path for path in package.rglob("*.py")
                 if "tests" not in path.relative_to(package).parts
                 and not path.is_relative_to(package / "testing"))
    paths.update(SCRIPT_DIRECTORY / name for name in GOVERNED_TEST_FILES)
    return tuple(sorted(paths))
