"""Preserve the observation deadline across polling and runner waits."""

import sys
from pathlib import Path
import tempfile
from types import SimpleNamespace
from unittest.mock import patch

repository_root = str(Path(__file__).resolve().parents[4])
if repository_root not in sys.path:
    sys.path.insert(0, repository_root)

from scripts.acceptance.native.tests.support import NoCommands
from scripts.acceptance.native.tests.support import task_owner
from scripts.acceptance.supervisor import observation as supervisor_observation
from scripts.acceptance.tasks import operations as tasks_operations
from scripts.acceptance.native.tests.support import invoke_with_invalid_arguments
from scripts.acceptance.evidence.validation import AcceptanceFailure
from scripts.acceptance.native.task_ops import NativeAcceptanceTaskOps
from scripts.acceptance.processes.operations import Processes
from scripts.acceptance.evidence.files import write_json
from scripts.acceptance.native.tests.leasefixture import TimeoutLeaseFixture


class RunnerPollingTests(TimeoutLeaseFixture):
    def test_provider_status_polling_passes_remaining_timeout_to_client(self):
        root = "a" * 32
        task = "b" * 32
        clock = [0.0]
        calls = []
        running = {"label": f"delegate:{root}:{task}", "status": {"Running": {}}}
        done = {"label": f"delegate:{root}:{task}",
                "status": {"Done": {"result": "Success"}}}
        responses = iter((running, done))

        def client(_name, _operation, timeout):
            calls.append((clock[0], timeout))
            clock[0] += 0.4
            row = next(responses)
            return SimpleNamespace(json=lambda: {"tasks": {"7": row}})

        def sleep(delay):
            clock[0] += delay

        observed = supervisor_observation.wait_runner_terminal(
            client, root, task, "Success", timeout=1.0,
            sleep_fn=sleep, monotonic_fn=lambda: clock[0])

        self.assertEqual(observed, done)
        self.assertEqual(len(calls), 2)
        self.assertGreater(calls[0][1], calls[1][1])
        self.assertLessEqual(calls[0][1], 1.0)
        self.assertLessEqual(calls[1][1], 1.0 - calls[1][0])

    def test_runner_polling_clamps_slow_calls_and_pauses_to_the_deadline(self):
        root, task = "a" * 32, "b" * 32
        clock, calls, sleeps = [0.0], [], []
        running = {"label": f"delegate:{root}:{task}", "status": {"Running": {}}}

        def slow_client(_name, _operation, timeout):
            calls.append((clock[0], timeout))
            clock[0] += 3.0
            return SimpleNamespace(json=lambda: {"tasks": {"7": running}})

        def sleep(delay):
            sleeps.append(delay)
            clock[0] += delay

        with self.assertRaisesRegex(RuntimeError, "not observed within acceptance deadline"):
            supervisor_observation.wait_runner_terminal(
                slow_client, root, task, "Success", timeout=10.0,
                sleep_fn=sleep, monotonic_fn=lambda: clock[0], poll_seconds=5)
        # The second call overruns the deadline; no pause or later call follows it.
        self.assertEqual(calls, [(0.0, 10.0), (8.0, 2.0)])
        self.assertEqual(sleeps, [5])
        self.assertEqual(clock[0], 11.0)
        clock[0], calls[:], sleeps[:] = 0.0, [], []
        with self.assertRaisesRegex(RuntimeError, "not observed within acceptance deadline"):
            supervisor_observation.wait_runner_terminal(
                slow_client, root, task, "Success", timeout=12.0,
                sleep_fn=sleep, monotonic_fn=lambda: clock[0], poll_seconds=5)
        self.assertEqual(calls, [(0.0, 12.0), (8.0, 4.0)])
        self.assertEqual(sleeps, [5, 1.0])
        self.assertEqual(clock[0], 12.0)

    def test_runner_polling_keeps_the_positional_contract_and_refuses_bad_intervals(self):
        root, task = "a" * 32, "b" * 32
        clock, calls, sleeps = [0.0], [], []
        running = {"label": f"delegate:{root}:{task}", "status": {"Running": {}}}

        def client(_name, _operation, timeout):
            calls.append(timeout)
            return SimpleNamespace(json=lambda: {"tasks": {"7": running}})

        def sleep(delay):
            sleeps.append(delay)
            clock[0] += delay

        # The legacy seven-positional invocation; an eighth positional is refused.
        legacy_arguments = (client, root, task, "Success", 0.25, sleep, lambda: clock[0])
        invalid_positional_arguments = legacy_arguments + (5,)
        with self.assertRaisesRegex(RuntimeError, "not observed"):
            supervisor_observation.wait_runner_terminal(*legacy_arguments)
        # The legacy 0.1s cadence holds; the last pause is clamped to the deadline.
        self.assertEqual((len(calls), sleeps[:2]), (3, [0.1, 0.1]))
        self.assertAlmostEqual(sleeps[2], 0.05)
        self.assertAlmostEqual(clock[0], 0.25)
        with self.assertRaises(TypeError):
            invoke_with_invalid_arguments(supervisor_observation.wait_runner_terminal, invalid_positional_arguments, {})
        for interval in (0, -1, float("inf"), float("nan"), True):
            with self.subTest(interval=interval), \
                    self.assertRaisesRegex(AcceptanceFailure, "poll interval"):
                supervisor_observation.wait_runner_terminal(
                    client, root, task, "Success", timeout=1.0, poll_seconds=interval)
        self.assertEqual(len(calls), 3)

    def test_task_ledgers_forward_their_poll_interval_to_the_canonical_observer(self):
        observed = []

        def observer(*_args, poll_seconds, **_options):
            observed.append(poll_seconds)
            raise RuntimeError("observer reached")

        legacy = tasks_operations.NativeTaskOps(
            NoCommands(), Path("/delegate"), Path("/runner"), Path("/pueue"),
            Path("/base"), Path("/state"), Path("/evidence"))
        explicit = tasks_operations.NativeTaskOps(
            NoCommands(), Path("/delegate"), Path("/runner"), Path("/pueue"),
            Path("/base"), Path("/state"), Path("/evidence"), runner_poll_seconds=5)
        native = NativeAcceptanceTaskOps(task_owner(self,
            provider="codex:exec", processes=NoCommands(), delegate=Path("/delegate"), runner=Path("/runner"),
            pueue=Path("/pueue"), base=Path("/base"), state=Path("/state"),
            output=Path("/evidence")))
        with patch("scripts.acceptance.tasks.operations.wait_runner_terminal", observer):
            for ops in (legacy, explicit, native):
                ops.root_id = "a" * 32
                with self.assertRaisesRegex(RuntimeError, "observer reached"):
                    ops.wait_task("fresh", "b" * 32)
        self.assertEqual(observed, [0.1, 5, 5])

    def test_runner_polling_returns_only_the_exact_observed_terminal_row(self):
        root, task = "a" * 32, "b" * 32
        clock = [0.0]
        killed = {"label": f"delegate:{root}:{task}", "status": {"Done": {"result": "Killed"}}}
        done = {"label": f"delegate:{root}:{task}", "status": {"Done": {"result": "Success"}}}
        responses = iter(({**killed, "status": {"Queued": {}}}, done, killed))

        def client(_name, _operation, timeout):
            self.assertGreater(timeout, 0)
            row = next(responses)
            return SimpleNamespace(json=lambda: {"tasks": {"7": row}})

        def sleep(delay):
            clock[0] += delay

        observed = supervisor_observation.wait_runner_terminal(
            client, root, task, "Success", timeout=10.0,
            sleep_fn=sleep, monotonic_fn=lambda: clock[0], poll_seconds=5)
        self.assertIs(observed, done)
        self.assertEqual(clock[0], 5.0)
        with self.assertRaisesRegex(AcceptanceFailure, "supervisor result 'Killed'"):
            supervisor_observation.wait_runner_terminal(
                client, root, task, "Success", timeout=10.0,
                sleep_fn=sleep, monotonic_fn=lambda: clock[0], poll_seconds=5)

    def test_native_runner_wait_bounds_retained_status_captures(self):
        with tempfile.TemporaryDirectory(prefix="native-runner-poll-") as directory:
            root = Path(directory)
            label = "delegate:" + "a" * 32 + ":" + "b" * 32
            write_json(root / "status.json",
                            {"tasks": {"7": {"label": label, "status": {"Running": {}}}}})
            pueue = root / "pueue"
            pueue.write_text(f"#!/bin/sh\nexec cat '{root / 'status.json'}'\n")
            pueue.chmod(0o700)
            owner = task_owner(self,
                provider="codex:exec",
                processes=Processes(root / "processes", {"PATH": "/usr/bin:/bin"}),
                delegate=pueue, runner=pueue, pueue=pueue, base=root, state=root / "state",
                output=root / "evidence")
            ops = NativeAcceptanceTaskOps(owner)
            ops.bind_supervisor(root / "pueue.yml")
            ops.root_id = "a" * 32
            clock, sleeps = [0.0], []
            virtual = SimpleNamespace(monotonic=lambda: clock[0],
                                      sleep=lambda delay: (sleeps.append(delay),
                                                           clock.__setitem__(0, clock[0] + delay)))
            with patch("scripts.acceptance.tasks.operations.time", virtual), \
                    self.assertRaisesRegex(RuntimeError, "not observed"):
                ops.wait_task("fresh", "b" * 32)
            captures = sorted(owner.processes.directory.iterdir())

        expected_calls = int(ops.watch_seconds / ops.runner_poll_seconds)
        self.assertEqual((ops.watch_seconds, ops.runner_poll_seconds), (330, 5))
        self.assertEqual(sleeps, [5] * expected_calls)
        self.assertEqual([path.name for path in captures],
                         [f"{index:03d}-runner-status" for index in range(1, expected_calls + 1)])
        self.assertEqual(len(owner.processes.entries), expected_calls)
