"""Check service-manager identity, readiness and exact shutdown."""

import fcntl
import os
from pathlib import Path
import subprocess
import sys
import time
import unittest
from unittest.mock import patch

repository_root = str(Path(__file__).resolve().parents[5])
if repository_root not in sys.path:
    sys.path.insert(0, repository_root)

from scripts.acceptance.private_cli.scheduler import acceptance as application
from scripts.acceptance.private_cli.scheduler import service as native
from scripts.acceptance.private_cli.errors import AcceptanceBlocked
from scripts.acceptance.private_cli.scheduler.tests.driver import DriverFixture


class ServiceOwnershipTests(DriverFixture):
    def properties(self, service):
        return {"Id": service.unit, "Description": service.unit, "Transient": "yes", "KillMode": "process", "Delegate": "yes", "ExitType": "cgroup",
                "LoadState": "loaded", "InvocationID": "e" * 32, "MainPID": "123", "ActiveState": "active",
                "Result": "success", "ExecMainStatus": "0"}

    def test_systemd_degraded_manager_still_starts_owned_transient_service(self):
        service = self.service()
        (service.directory / "stderr").write_text("scheduler phase=runtime schedule_id= task_id= code=ready\n")
        completed = [subprocess.CompletedProcess([], 1, "degraded\n", ""), subprocess.CompletedProcess([], 0, "", "")]
        with (patch.object(service, "control", side_effect=completed) as control,
              patch.object(service, "properties", side_effect=[{"LoadState": "not-found"}, self.properties(service)]),
              patch.object(native, "owner_released", return_value=False)):
            service.start()
        self.assertTrue(service.started)
        command = control.call_args_list[1].args[0]
        self.assertIn("--property=KillMode=process", command)
        self.assertIn("--property=Delegate=yes", command)
        self.assertIn("--property=ExitType=cgroup", command)
        self.assertIn("--property=TimeoutStopSec=infinity", command)
        self.assertIn("--property=SendSIGKILL=no", command)
        self.assertIn(f"--unit={service.unit}", command)
        self.assertIn("--expand-environment=no", command)
        env_index = command.index("/usr/bin/env")
        self.assertEqual(command[env_index + 1], "-i")
        self.assertIn("HOME=" + self.lifetime.env["HOME"], command)

    def test_restart_uses_separate_owned_service_and_retains_original_for_cleanup(self):
        case = self.case(self.service())
        original = case.service
        with patch.object(original, "stop") as stop, patch.object(native.SchedulerService, "start") as start:
            case.restart()
        stop.assert_called_once()
        start.assert_called_once()
        self.assertEqual(case.previous_services, [original])
        self.assertNotEqual(case.service.directory, original.directory)
        self.assertNotEqual(case.service.unit, original.unit)
        self.assertEqual(case.service.state, original.state)

    def test_retirement_attempts_prior_generation_after_current_failure(self):
        case = self.case(self.service())
        previous = native.SchedulerService(self.lifetime, self.state, self.base / "delegate", time.monotonic() + 30,
                                           generation=1)
        case.previous_services.append(previous)
        failure = RuntimeError("current retirement failed")
        with (patch.object(case.service, "retire", side_effect=failure),
              patch.object(previous, "retire") as retire_previous):
            with self.assertRaises(BaseExceptionGroup) as raised:
                application.retire_case_services(case)
        retire_previous.assert_called_once()
        self.assertEqual(raised.exception.exceptions, (failure,))

    def test_unavailable_manager_is_blocked_before_service_registration(self):
        service = self.service()
        with patch.object(service, "control", return_value=subprocess.CompletedProcess([], 1, "offline\n", "")):
            with self.assertRaisesRegex(AcceptanceBlocked, "systemd-user-manager-unavailable"):
                service.start()
        self.assertFalse(service.attempted)

    def test_existing_unit_is_never_adopted_or_stopped(self):
        service = self.service()
        with (patch.object(service, "control", return_value=subprocess.CompletedProcess([], 0, "running\n", "")),
              patch.object(service, "properties", return_value={"LoadState": "loaded"}),
              patch.object(service, "check") as check):
            with self.assertRaisesRegex(RuntimeError, "already exists"):
                service.start()
            service.stop()
        check.assert_not_called()

    def test_stop_targets_only_same_systemd_invocation_and_requires_clean_exit(self):
        service = self.service()
        service.attempted = service.started = True
        service.invocation = "e" * 32
        running = self.properties(service)
        stopped = {**running, "MainPID": "0", "ActiveState": "inactive"}
        with (patch.object(service, "properties", side_effect=[running, stopped]),
              patch.object(service, "check") as check, patch.object(native, "owner_released", return_value=True)):
            service.stop()
        check.assert_called_once_with(["systemctl", "--user", "--no-block", "stop", service.unit])
        self.assertTrue(service.stopped)

    def test_replaced_unit_refuses_stop(self):
        service = self.service()
        service.attempted = service.started = True
        service.invocation = "f" * 32
        with patch.object(service, "properties", return_value=self.properties(service)), patch.object(service, "check") as check:
            with self.assertRaisesRegex(RuntimeError, "replaced"):
                service.stop()
        check.assert_not_called()
        self.assertFalse(service.stopped)

    def test_unclean_service_exit_cannot_become_a_successful_stop(self):
        service = self.service()
        service.attempted = service.started = True
        stopped = {**self.properties(service), "MainPID": "0", "ActiveState": "failed", "ExecMainStatus": "1"}
        with (patch.object(service, "properties", side_effect=[self.properties(service), stopped]),
              patch.object(service, "check")):
            with self.assertRaisesRegex(RuntimeError, "stop cleanly"):
                service.stop()
        self.assertFalse(service.stopped)

    def test_draining_unit_proves_scheduler_exit_without_claiming_unit_retirement(self):
        service = self.service()
        service.attempted = service.started = True
        service.invocation = "e" * 32
        draining = {**self.properties(service), "MainPID": "0", "ActiveState": "deactivating"}
        with (patch.object(service, "properties", side_effect=[self.properties(service), draining]),
              patch.object(service, "check") as check, patch.object(native, "owner_released", return_value=True)):
            service.stop()
        check.assert_called_once_with(["systemctl", "--user", "--no-block", "stop", service.unit])
        self.assertTrue(service.stopped)

    def test_stop_request_alone_does_not_prove_scheduler_exit(self):
        service = self.service()
        service.invocation = "e" * 32
        with patch.object(service, "properties", return_value=self.properties(service)):
            self.assertFalse(service.linux_scheduler_stopped())

    def test_already_exited_scheduler_is_never_stopped_again(self):
        service = self.service()
        service.attempted = service.started = True
        service.invocation = "e" * 32
        exited = {**self.properties(service), "MainPID": "0"}
        with patch.object(service, "properties", return_value=exited), patch.object(service, "check") as check:
            with self.assertRaisesRegex(RuntimeError, "not live before orderly stop"):
                service.stop()
        check.assert_not_called()
        self.assertFalse(service.stopped)

    def test_launchd_configuration_preserves_children_and_cleans_scheduler_environment(self):
        command = native.scheduler_command(self.base / "with spaces" / "delegate", self.state, self.lifetime.env)
        definition = native.launchd_definition("org.delegate.unit", command, self.base)
        self.assertIs(definition["AbandonProcessGroup"], True)
        self.assertIs(definition["KeepAlive"], False)
        self.assertIs(definition["RunAtLoad"], True)
        self.assertEqual(definition["ProgramArguments"], command)
        self.assertEqual(command[:2], ["/usr/bin/env", "-i"])
        self.assertIn(str(self.base / "with spaces" / "delegate"), command)
        self.assertNotIn("EnvironmentVariables", definition)

    def test_mac_stop_boots_out_exact_owned_job_and_joins_lease(self):
        service = self.service("Darwin")
        service.attempted = service.started = True
        with (patch.object(service, "check") as check, patch.object(service, "launchd_absent", return_value=True),
              patch.object(native, "owner_released", return_value=True) as released):
            service.stop()
        check.assert_called_once_with(["launchctl", "bootout", service.target])
        released.assert_called_once_with(self.state)
        self.assertTrue(service.stopped)

    def test_unknown_bootout_error_is_not_job_absence(self):
        service = self.service("Darwin")
        with patch.object(service, "control", return_value=subprocess.CompletedProcess([], 1, "", "permission denied")):
            with self.assertRaisesRegex(RuntimeError, "absence"):
                service.launchd_absent()

    def test_transport_environment_drops_secrets_and_keeps_manager_coordinates(self):
        with patch.dict(os.environ, {"SECRET_TOKEN": "unit-secret", "DBUS_SESSION_BUS_ADDRESS": "unix:path=unit", "XDG_RUNTIME_DIR": str(self.parent)}, clear=True):
            selected = native.manager_environment()
        self.assertNotIn("SECRET_TOKEN", selected)
        self.assertEqual(selected["DBUS_SESSION_BUS_ADDRESS"], "unix:path=unit")
        self.assertEqual(selected["XDG_RUNTIME_DIR"], str(self.parent))

    def test_scheduler_join_proof_reads_actual_owner_lock(self):
        directory = self.state / ".scheduler"
        directory.mkdir()
        with (directory / "owner.lock").open("xb+") as stream:
            fcntl.flock(stream, fcntl.LOCK_EX | fcntl.LOCK_NB)
            self.assertFalse(native.owner_released(self.state))
            fcntl.flock(stream, fcntl.LOCK_UN)
            self.assertTrue(native.owner_released(self.state))

    def test_service_ready_requires_the_post_lease_runtime_diagnostic(self):
        service = self.service()
        self.assertFalse(service.ready())
        output = service.directory / "stderr"
        output.write_text("scheduler phase=claim schedule_id=x task_id=y code=armed\n")
        self.assertFalse(service.ready())
        output.write_text("scheduler phase=runtime schedule_id= task_id= code=ready\n")
        self.assertTrue(service.ready())


if __name__ == "__main__":
    unittest.main()
