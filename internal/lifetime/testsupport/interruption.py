"""Native stimuli for one re-executed Python fixture. Only the current process can be interrupted."""

import __main__
import os
from pathlib import Path
import secrets
import select
import signal
import stat
import sys
import threading


DRIVER = "scripts.acceptance.private_cli.tests.interruption.driver"
_CLEANUP = frozenset({"success-cleanup", "error-cleanup", "outer-cleanup"})


def _require_pipe():
    if sys.stdin.fileno() != 0 or not stat.S_ISFIFO(os.fstat(0).st_mode):
        raise RuntimeError("fixture trigger must use its dedicated input pipe")


def _receive() -> bytes:
    if not select.select([0], [], [], 20)[0]:
        raise TimeoutError("fixture trigger did not arrive")
    # The sole writer sends one short atomic command, then waits for acknowledgement or exit.
    return os.read(0, 256)


class DriverInterruption:
    """Bind one native stimulus to the exact role at the driver's readiness barrier."""

    def __init__(self):
        if (__main__.__spec__ is None or __main__.__spec__.name != DRIVER
                or sys.orig_argv[1:4] != ["-u", "-m", DRIVER]):
            raise RuntimeError("not an interruption test child")
        if sys.argv[1:] == ["cleanup-child"]:
            self._role = "cleanup-child"
        elif len(sys.argv) == 4 and sys.argv[2] in ("ordinary", "refused") and (
                sys.argv[3] == "body" or sys.argv[3] in _CLEANUP):
            self._role = sys.argv[3]
        else:
            raise RuntimeError("invalid interruption test role")
        _require_pipe()
        self._pid = os.getpid()
        self._started = False
        self._delivered = False
        self._repeated = False

    def await_trigger(self):
        if self._started or self._pid != os.getpid() or threading.current_thread() is not threading.main_thread():
            raise RuntimeError("interruption already attempted or invocation changed")
        self._started = True
        challenge = f"ready {self._role} {self._pid} {secrets.token_hex(16)}"
        done = threading.Event()
        errors: list[BaseException] = []

        def receive():
            try:
                command = _receive()
                if self._pid != os.getpid():
                    raise RuntimeError("interruption test invocation changed")
                if command == f"{challenge} TERM\n".encode():
                    signal.raise_signal(signal.SIGTERM)
                elif self._role != "cleanup-child" and command == f"{challenge} INT\n".encode():
                    signal.raise_signal(signal.SIGINT)
                elif self._role == "body" and command == f"{challenge} HUP\n".encode():
                    signal.raise_signal(signal.SIGHUP)
                else:
                    raise RuntimeError("unconfirmed interruption test trigger")
                self._delivered = True
            except BaseException as error:
                errors.append(error)
            finally:
                done.set()

        # The event remembers early delivery. Unlike pause(), it cannot strand
        # the main thread when the signal arrives just before the wait.
        receiver = threading.Thread(target=receive, name="fixture-interruption")
        receiver.start()
        try:
            print(challenge, flush=True)
            if not done.wait(timeout=22):
                raise TimeoutError("interruption test receiver timed out")
        finally:
            receiver.join(timeout=22)
            if receiver.is_alive():
                raise RuntimeError("interruption test receiver did not join")
        if errors:
            raise errors[0]
        if self._role not in _CLEANUP:
            raise RuntimeError("immediate interruption was ignored")
        print("deferred", flush=True)
        if _receive() != b"release\n":
            raise RuntimeError("owned cleanup release was not received")

    def interrupt_unwinding(self):
        if (not self._delivered or self._repeated or self._role == "cleanup-child"
                or self._pid != os.getpid() or threading.current_thread() is not threading.main_thread()):
            raise RuntimeError("no matching driver interruption to follow")
        self._repeated = True
        signal.raise_signal(signal.SIGTERM)
        signal.raise_signal(signal.SIGHUP)
        signal.raise_signal(signal.SIGINT)


def capture_invocation() -> tuple[list[str], bytes]:
    """Supply a fixed self-TERM child and matching one-shot input for the capture owner."""
    token = secrets.token_hex(16)
    return [sys.executable, "-I", str(Path(__file__).resolve()), "capture", token], f"capture {token}\n".encode()


def _capture():
    _require_pipe()
    if (__name__ != "__main__" or len(sys.argv) != 3 or sys.argv[1] != "capture"
            or not sys.flags.isolated or sys.orig_argv[1:3] != ["-I", str(Path(__file__).resolve())]):
        raise RuntimeError("invalid capture test invocation")
    token = sys.argv[2]
    if (len(token) != 32 or any(c not in "0123456789abcdef" for c in token)
            or _receive() != f"capture {token}\n".encode()):
        raise RuntimeError("unconfirmed capture test trigger")
    signal.raise_signal(signal.SIGTERM)
    raise RuntimeError("capture test interruption was ignored")


if __name__ == "__main__":
    _capture()
