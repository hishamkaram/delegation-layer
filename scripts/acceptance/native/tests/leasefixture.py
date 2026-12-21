"""Create native timeout operations and owned fixture writers."""

from pathlib import Path
from contextlib import ExitStack
from io import FileIO
import os
import unittest
from types import SimpleNamespace
from unittest.mock import Mock, patch
from typing import Callable

from scripts.acceptance.directories import operations as directories_operations
from scripts.acceptance.native import workflow as gate
from scripts.acceptance.native.timeouts import TimeoutFifoLease
from scripts.acceptance.native.timeouts import TimeoutLeaseOwner


class TimeoutLeaseFixture(unittest.TestCase):
    def _timeout_lease_operation(self, root: Path, resources: ExitStack) -> gate.NativeAcceptance:
        output = root / "evidence"
        workspace = root / "workspace"
        briefs = root / "briefs"
        output.mkdir(parents=True)
        owner = directories_operations.DirectoryOwner()
        owned_directories = None

        def release_pins():
            if owned_directories is None:
                owner.release()
            else:
                for token in owned_directories:
                    directories_operations.release_owned_directory(token)

        resources.callback(release_pins)
        workspace_token = owner.create("timeout workspace", workspace, root)
        briefs_token = owner.create("timeout briefs", briefs, root)
        timeout_state = TimeoutLeaseOwner(workspace_token.directory, True, owner)
        for lease in timeout_state.leases.values():
            resources.callback(lease.close)
        raw_token = owner.create("raw process captures", output / "processes", output)
        operation = object.__new__(gate.NativeAcceptance)
        operation.success_candidate = None
        operation.output = output
        operation.workspace = workspace_token.directory
        operation.briefs = briefs_token.directory
        operation.owned_directories = owner.transfer()
        owned_directories = operation.owned_directories
        self.enterContext(patch.object(operation, "processes", SimpleNamespace(capture_root=raw_token), create=True))
        operation.timeout_state = timeout_state
        return operation

    @staticmethod
    def _timeout_owner(capture: Callable[[Path], bool]) -> TimeoutLeaseOwner:
        owner = TimeoutLeaseOwner(Path("/"), False, directories_operations.DirectoryOwner())
        owner.capture = Mock(side_effect=capture)
        return owner

    @staticmethod
    def _timeout_writer(lease: TimeoutFifoLease, resources: ExitStack) -> FileIO:
        descriptor = os.open(lease.path, os.O_WRONLY | os.O_NONBLOCK)
        return resources.enter_context(os.fdopen(descriptor, "wb", buffering=0))
