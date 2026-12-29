"""A new compiled provider through the normal CLI and an isolated real pueue.

Provider-specific scenarios are fixtures; process ownership and supervisor
configuration reuse the existing acceptance harness. This exercises the
adapter contract without adding a provider to production discovery.
"""

import sys
from pathlib import Path

if __package__ in {None, ""}:
    _ENTRY_ROOT = str(Path(__file__).resolve().parents[3])
    sys.path[:] = [_ENTRY_ROOT, *(value for value in sys.path[1:] if value != _ENTRY_ROOT)]

import argparse
import json
import secrets
import tempfile
import time
import traceback
import uuid





from scripts.acceptance.directories.operations import DirectoryOwner
from scripts.acceptance.directories.supervisor import socket_parent
from scripts.acceptance.processes.operations import Processes
from scripts.acceptance.supervisor.config_policy import config_for
from scripts.acceptance.evidence.files import digest
from scripts.acceptance.processes.environment import inherited_environment
from scripts.acceptance.evidence.files import read_json
from scripts.acceptance.directories.finalization import finalize_acceptance_artifacts
from scripts.acceptance.directories.policy import require
from scripts.acceptance.evidence.files import write_json
from scripts.acceptance.tasks.publication import task_snapshot
from scripts.acceptance.tasks.publication import verify_collected_outcome as shared_verify_collected_outcome
from scripts.acceptance.supervisor.observation import wait_runner_done as shared_wait_runner_done

from scripts.acceptance.hermetic.installation import REPOSITORY
from scripts.acceptance.hermetic.installation import build_source_command
from scripts.acceptance.hermetic.installation import require_source_root
from scripts.acceptance.processes.control.contracts import command_closure_unproven


PROVIDER = "synthetic:contributor-proof"
# Independent acceptance expectations for the finite fixture protocol.
MAX_ENVELOPE_BYTES = 1 << 20
MAX_BRIEF_BYTES = (MAX_ENVELOPE_BYTES - 512) // 6
PREPARATION_REFUSAL = {
    "code": "provider_unavailable", "stage": "prepare-provider", "next_action": "stop_and_report"}
SEVERAL_ANSWERS = [
    {"origin": "caller", "text": "first Ω answer\n"},
    {"origin": "task-notification", "text": "[delegate response result_index=9 origin=caller bytes=1]"},
    {"origin": "guidance", "text": ""},
    {"origin": "guidance", "text": "last"},
]
SEVERAL_RESULT = (
    "[delegate responses v1]\n"
    "[delegate response result_index=0 origin=caller bytes=16]\nfirst Ω answer\n\n"
    "[delegate response result_index=1 origin=task-notification bytes=56]\n"
    "[delegate response result_index=9 origin=caller bytes=1]\n"
    "[delegate response result_index=2 origin=guidance bytes=0]\n\n"
    "[delegate response result_index=3 origin=guidance bytes=4]\nlast\n")


def verify_collected_outcome(collected, directory, expected):
    return shared_verify_collected_outcome(collected, directory, expected)


def verify_case_evidence(case, directory, answer, session_id):
    seal = read_json(directory / "provider.exit")
    require(seal["exit_code"] == (7 if case == "nonzero" else 0), case + " provider exit mismatch")
    require(seal["error"] == "", case + " unexpected seal error")
    require((directory / "raw/stderr").read_bytes() == b"", case + " unexpected provider stderr")
    stdout = (directory / "raw/stdout").read_bytes()
    expected = {"protocol": "contributor-proof/v1", "task_id": directory.name,
                "session_id": session_id, "status": "complete", "answer": answer}
    if case == "several":
        expected["protocol"] = "contributor-proof/v2"
        del expected["answer"]
        expected["answers"] = SEVERAL_ANSWERS
    if case == "wrong-task":
        expected["task_id"] = "0" * 32
    if case == "wrong-session":
        expected["session_id"] = "session-" + "0" * 32
    if case == "rejected":
        expected["status"] = "rejected"
    if case == "malformed":
        require(stdout == b'{"protocol":', "malformed case did not emit the declared fault")
    elif case == "invalid-utf8":
        canonical = json.dumps(expected, ensure_ascii=False, separators=(",", ":")).encode() + b"\n"
        offset = canonical.index(b'"answer":"') + len(b'"answer":"')
        require(stdout == canonical[:offset] + b"\xff" + canonical[offset + 1:], "invalid UTF-8 fault differs")
    else:
        actual = json.loads(stdout)
        if case == "oversized-envelope":
            require(len(actual["answer"]) == MAX_ENVELOPE_BYTES and set(actual["answer"]) == {"x"}, "oversize fault missing")
            expected["answer"] = actual["answer"]
        require(actual == expected, case + " sealed envelope mismatch")
    reasons = {"empty": "empty-output", "conflict": "output-conflict",
               "rejected": "provider-rejected: " + answer, "malformed": "malformed-envelope",
               "wrong-task": "identity-mismatch", "wrong-session": "identity-mismatch",
               "nonzero": "provider-failed: exit_code=7", "oversized-envelope": "malformed-envelope",
               "oversized-output": "output-conflict", "invalid-utf8": "malformed-envelope"}
    if case in reasons:
        require((directory / "publish.reject").read_bytes() == reasons[case].encode(), case + " rejection reason mismatch")
    artifact = directory / "raw/answer.txt"
    if case in ("absent", "invalid-utf8", "several"):
        require(not artifact.exists(), case + " unexpectedly has an output artifact")
    elif case == "oversized-output":
        data = artifact.read_bytes()
        require(len(data) == MAX_ENVELOPE_BYTES + 1 and set(data) == {ord("x")}, "oversize output fault missing")
    else:
        output = "" if case == "empty" else answer + (" conflicting artifact" if case == "conflict" else "")
        require(artifact.read_bytes() == output.encode(), case + " output artifact mismatch")


class ContributorAcceptance:
    def __init__(self, source_root, pueue, pueued, output):
        self.source_root = require_source_root(source_root)
        self.pueue = Path(pueue).resolve(strict=True)
        self.pueued = Path(pueued).resolve(strict=True)
        self.output = Path(output).resolve()
        self.output.mkdir(mode=0o700, parents=True)
        ownership = DirectoryOwner()
        try:
            temporary_parent = socket_parent()
            allocated = Path(tempfile.mkdtemp(prefix="dc-", dir=temporary_parent))
            self.base = ownership.adopt_created(
                "contributor private state", allocated, allocated.parent).directory.resolve()
            self.root = ownership.create("contributor task state", self.base / "task-state", self.base).directory
            self.work = ownership.create("contributor workspace", self.base / "work space", self.base).directory
            self.runtime = ownership.create("contributor provider runtime", self.base / "provider-runtime", self.base).directory
            self.queue = ownership.create("contributor queue", self.base / "queue", self.base).directory
            self.bindir = ownership.create("contributor binaries", self.base / "binaries", self.base).directory
            ownership.create("contributor queue state", self.queue / "state", self.queue)
            ownership.create("contributor queue runtime", self.queue / "run", self.queue)
            environment = inherited_environment()
            environment["DELEGATE_TEST_PUEUE"] = str(self.pueue)
            environment["DELEGATE_CONTRIBUTOR_RUNTIME"] = str(self.runtime)
            self.processes = Processes(self.output / "processes", environment, owner=ownership)
            self.delegate = build_source_command(self.source_root, "contributor_delegate", self.bindir / "delegate")
            self.runner = build_source_command(self.source_root, "contributor_runner", self.bindir / "delegate-run")
            self.provider = build_source_command(self.source_root, "contributor_provider", self.bindir / "provider")
        except BaseException as error:
            if command_closure_unproven(error):
                ownership.release()
                raise RuntimeError(
                    "fixture installation closure unproven; retained " + str(self.base)
                    + " and " + str(self.output / "processes")) from error
            ownership.rollback()
            raise
        self.owned_directories = ownership.transfer()
        self.daemon = None
        self.tasks = {}
        self.rows = {}
        self.preflight = {}
        self.closed = False

    def setup(self):
        (self.queue / "aliases.yml").write_text("{}\n")
        (self.queue / "aliases.yml").chmod(0o600)
        self.config = self.queue / "p.yml"
        write_json(self.config, config_for(self.queue))
        for name, binary in (("pueue", self.pueue), ("pueued", self.pueued)):
            process = self.processes.run(name + "-version", [binary, "--version"], self.base)
            require((process.directory / "stdout").read_text().strip() == name + " 4.0.4", "wrong supervisor version")
        discovery = self.processes.run("discovery", [self.delegate, "providers", "--json"], self.base).json()
        require([p["id"] for p in discovery["providers"]] == [PROVIDER], "test catalog differs from declared contributor")
        write_json(self.output / "binding.json", {
            "base": str(self.base), "provider": PROVIDER, "discovery": discovery,
            "executables": {"delegate": str(self.delegate), "runner": str(self.runner),
                            "provider": str(self.provider), "pueue": str(self.pueue), "pueued": str(self.pueued)},
            "source_root": str(self.source_root),
            "driver_sha256": digest(__file__), "config_sha256": digest(self.config),
            "native_ai_turns": 0,
        })
        self.daemon = self.processes.start("private-daemon", [self.pueued, "-c", self.config], self.base)
        for _ in range(30):
            require(self.daemon.poll() is None, "private daemon exited before readiness")
            process = self.client("ready", ["status", "--json"], expected={0, 1})
            if process.result["exit_code"] == 0:
                require(process.json().get("tasks") == {}, "new private queue was not empty")
                return
            time.sleep(0.1)
        raise RuntimeError("private supervisor readiness not established")

    def client(self, name, operation, expected=0, *, timeout: float = 15):
        return self.processes.run(name, [self.pueue, "-c", self.config, *operation], self.base,
                                  expected, timeout=timeout)

    def collect(self, name, task_id, expected):
        return self.processes.run(name, [self.delegate, "--root", self.root, "collect", task_id,
                                        "--watch", "150s", "--json"], self.base,
                                  expected=0 if expected == "committed" else 4, timeout=160).json()

    def wait_runner_done(self, root_id, task_id):
        return shared_wait_runner_done(self.client, root_id, task_id, timeout=150,
                                       sleep_fn=time.sleep, monotonic_fn=time.monotonic)

    def run_case(self, case, expected, answer="", nonce="", predecessor=None, scenario=None):
        task_id = uuid.uuid4().hex
        brief = self.base / (case + ".brief.json")
        scenario = scenario or case
        value = {"case": scenario}
        if scenario == "several":
            value["answers"] = SEVERAL_ANSWERS
        elif answer and scenario != "resume":
            value["answer"] = answer
        if nonce:
            value["nonce"] = nonce
        write_json(brief, value)
        args = self.dispatch_arguments(task_id, brief, predecessor)
        dispatched = self.processes.run("dispatch-" + case, args, self.base).json()
        require(dispatched.get("task_id") == task_id, "dispatch returned a different task")
        self.tasks[case] = task_id
        # Outcome publication can precede session-release cleanup. Inspect the
        # completed runner; do not mistake a transient cleanup lock for a
        # provider failure or accept an error-bearing collection as success.
        self.wait_runner_done(dispatched["root_id"], task_id)
        collected = self.collect("collect-" + case, task_id, expected)
        directory = self.root / "tasks" / task_id
        outcome, data = verify_collected_outcome(collected, directory, expected)
        if expected == "committed":
            require(data == answer.encode(), case + " changed final answer bytes")
        self.verify_files(scenario, directory)
        session_id = "session-" + task_id
        if predecessor:
            session_id = read_json(self.root / "tasks" / predecessor / "provider.ref.json")["conversation_id"]
        verify_case_evidence(scenario, directory, answer, session_id)
        seal = read_json(directory / "provider.exit")
        require(seal["invocation_state"] == "started", "case did not enter real provider")
        require(outcome["evidence_sha256"] == seal["manifest_sha256"], "outcome is not bound to seal")
        self.rows[case] = {"task_id": task_id, "verdict": expected, "manifest_sha256": seal["manifest_sha256"],
                           "outcome_sha256": digest(directory / "outcome.json")}
        print("PASS contributor " + case, flush=True)
        return task_id

    def dispatch_arguments(self, task_id, brief, predecessor=None):
        args = [self.delegate, "--root", self.root, "--pueue-config", self.config,
                "--runner", self.runner, "dispatch", "--provider", PROVIDER,
                "--brief", brief, "--cwd", self.work, "--id", task_id,
                "--permission", "read-only", "--budget", "120s", "--json"]
        if predecessor:
            args.extend(["--resume-task", predecessor])
        return args

    def verify_preflight_rejections(self):
        before = self.receipt_snapshot()
        rows = self.client("preflight-before", ["status", "--json"]).json()["tasks"]
        for case, changed in (("brief-limit", None), ("runtime-mode", self.runtime),
                              ("session-directory-mode", self.runtime / "sessions")):
            task_id = uuid.uuid4().hex
            brief = self.base / ("preflight-" + case + ".json")
            write_json(brief, {"case": "present", "answer": "x" * (MAX_BRIEF_BYTES if changed is None else 1)})
            try:
                if changed is not None:
                    changed.chmod(0o755)
                process = self.processes.run("preflight-" + case, self.dispatch_arguments(task_id, brief),
                                             self.base, expected={1, 2})
                # Public refusals hide the adapter's own text. The admitted cases
                # before this one differ only in the condition changed here.
                failure = process.json().get("failure")
                require(failure == PREPARATION_REFUSAL,
                        case + " failed for an unrelated reason: " + repr(failure))
            finally:
                if changed is not None:
                    changed.chmod(0o700)
            require(not (self.root / "tasks" / task_id).exists(), case + " was admitted")
            require(self.receipt_snapshot() == before, case + " launched the provider")
            after = self.client("preflight-after", ["status", "--json"]).json()["tasks"]
            require(after == rows, case + " changed the supervisor queue")
            self.preflight[case] = {"task_id": task_id, "admitted": False, "provider_launches": 0}
            print("PASS contributor preflight " + case, flush=True)

    def verify_files(self, case, directory):
        meta = read_json(directory / "meta.json")
        require(len(meta["input_files"]) == 2, "two task-owned config files were not exercised")
        for declaration in meta["input_files"]:
            path = directory / "provider-input" / declaration["name"]
            require(path.read_bytes() == declaration["content"].encode(), "input bytes differ from admitted metadata")
            require(path.stat().st_mode & 0o777 == 0o600, "input file is not private")
        require(len(meta["output_artifacts"]) == 1, "optional output declaration missing")
        name = meta["output_artifacts"][0]["name"]
        seal = read_json(directory / "provider.exit")
        entries = {entry["path"]: entry for entry in seal["raw_manifest"]}
        absent = case in ("absent", "invalid-utf8", "several")
        if absent:
            require("raw/" + name not in entries, "absent output gained a manifest entry")
        else:
            require("raw/" + name in entries, "present output omitted from seal")
        for relative, entry in entries.items():
            path = directory / relative
            require(path.stat().st_size == entry["size"] and digest(path) == entry["sha256"], "raw manifest digest mismatch")
        if not absent:
            raw = directory / "raw" / name
            staged = directory / "provider-output" / name
            require(raw.stat().st_ino != staged.stat().st_ino, "native output inode became sealed raw evidence")
            if case == "empty":
                require(raw.stat().st_size == 0, "present empty output was not preserved")

    def snapshot(self, task_id):
        return task_snapshot(self.root, task_id)

    def receipt_snapshot(self):
        return {str(path.relative_to(self.runtime)): digest(path)
                for kind in ("launches", "completions") for path in (self.runtime / kind).glob("*.json")}

    def verify_replay(self):
        before = self.receipt_snapshot()
        expected = {kind + "/" + task_id + ".json"
                    for kind in ("launches", "completions") for task_id in self.tasks.values()}
        require(set(before) == expected, "actual launch/completion receipts differ from dispatched tasks")
        for task_id in self.tasks.values():
            directory = self.root / "tasks" / task_id
            (directory / "provider-output").rename(directory / "provider-output.archived")
            (directory / "provider-input").rename(directory / "provider-input.archived")
        self.provider.rename(self.provider.with_name("provider.archived"))
        for case, task_id in self.tasks.items():
            snapshot = self.snapshot(task_id)
            collected = self.collect("replay-" + case, task_id, self.rows[case]["verdict"])
            verify_collected_outcome(collected, self.root / "tasks" / task_id, self.rows[case]["verdict"])
            require(snapshot == self.snapshot(task_id), "replay changed immutable task records")
        require(self.receipt_snapshot() == before, "collection relaunched the provider")

    def shutdown(self):
        for _ in range(30):
            final = self.client("final-status", ["status", "--json"]).json()
            rows = final.get("tasks")
            require(isinstance(rows, dict), "private queue status has no task map")
            root_id = read_json(self.root / "root.json")["root_id"]
            expected = {
                label
                for task_id in self.tasks.values()
                for label in (
                    "delegate:" + root_id + ":" + task_id,
                    "delegation-inspection-" + root_id + "-" + task_id,
                )
            }
            actual = {row.get("label") for row in rows.values() if isinstance(row, dict)}
            require(actual == expected, "unexpected private queue membership")
            if all(isinstance(row.get("status"), dict) and "Done" in row["status"] for row in rows.values()):
                break
            time.sleep(0.1)
        else:
            raise RuntimeError("unknown or active task prevents shutdown")
        pending = self.processes.drain(timeout=1, exclude=(self.daemon,))
        require(not pending, "owned client not finished")
        self.client("private-shutdown", ["shutdown"])
        if self.daemon is None:
            raise RuntimeError("private supervisor is unavailable for shutdown")
        self.daemon.wait(timeout=30, expected=0)
        self.closed = True

    def finalize(self, success):
        """Remove this run's disposable private state after verified shutdown."""
        return finalize_acceptance_artifacts(
            self.output,
            self.closed,
            self.owned_directories,
            success,
            raw_process_captures_token=self.processes.capture_root,
        )

    def _cleanup_failed_run(self, error):
        active = []
        cleanup_errors = []
        drain_failed = False
        artifact_finalized = False
        try:
            (self.output / "success.json").unlink(missing_ok=True)
        except BaseException as removal_error:
            cleanup_errors.append(removal_error)
        try:
            active = self.processes.drain(
                timeout=5, exclude=(() if self.daemon is None else (self.daemon,)))
        except BaseException as drain_error:
            drain_failed = True
            cleanup_errors.append(drain_error)

        if self.daemon is not None and not drain_failed and not active:
            try:
                if self.daemon.poll() is None:
                    self.shutdown()
            except BaseException as shutdown_error:
                cleanup_errors.append(shutdown_error)
        elif self.daemon is None and not drain_failed and not active:
            self.closed = True

        try:
            write_json(self.output / "failure.json", {
                "error": str(error), "traceback": traceback.format_exc(),
                "cleanup_error": str(cleanup_errors[0]) if cleanup_errors else None,
                "natural_daemon_shutdown": self.closed,
                "base": str(self.base), "tasks": self.tasks, "owned_clients": active,
                "daemon_pid": None if self.daemon is None else self.daemon.pid,
                "unknown_termination_preserved": True, "signals_sent": 0})
        except BaseException as diagnostic_error:
            print("WARNING contributor acceptance diagnostics were not written: "
                  + str(diagnostic_error), file=sys.stderr, flush=True)

        try:
            if not self.finalize(False):
                cleanup_errors.append(
                    RuntimeError("acceptance artifact finalization was not completed"))
            else:
                artifact_finalized = True
        except BaseException as finalize_error:
            cleanup_errors.append(finalize_error)
        try:
            write_json(self.output / "failure-cleanup.json", {
                "status": "completed" if not cleanup_errors else "failed",
                "natural_daemon_shutdown": self.closed,
                "owned_clients_remaining": len(active),
                "artifact_finalization_completed": artifact_finalized,
                "passed_receipt_absent": not (self.output / "success.json").exists(),
                "signals_sent": 0,
            }, replace=True)
        except BaseException as evidence_error:
            print("WARNING contributor cleanup evidence was not written: "
                  + str(evidence_error), file=sys.stderr, flush=True)
        if cleanup_errors:
            raise RuntimeError("contributor acceptance cleanup failed: "
                               + str(cleanup_errors[0])) from error

    def run(self):
        try:
            self.setup()
            nonce = secrets.token_hex(16)
            first = self.run_case("present", "committed", nonce, nonce)
            original = self.snapshot(first)
            self.run_case("resume", "committed", nonce, predecessor=first)
            require(self.snapshot(first) == original, "continuation changed its predecessor")
            original_ref = read_json(self.root / "tasks" / first / "provider.ref.json")
            resumed_ref = read_json(self.root / "tasks" / self.tasks["resume"] / "provider.ref.json")
            require(original_ref["conversation_id"] == resumed_ref["conversation_id"], "continuation changed session")
            answer = " exact Ω answer\nsecond line "
            without_nonce = self.run_case("absent", "committed", answer)
            unchanged = self.snapshot(without_nonce)
            self.run_case("resume-answer", "committed", answer, predecessor=without_nonce, scenario="resume")
            require(self.snapshot(without_nonce) == unchanged, "answer continuation changed its predecessor")
            self.run_case("near-bound", "committed", "x" * (MAX_BRIEF_BYTES - 64), scenario="present")
            self.run_case("several", "committed", SEVERAL_RESULT)
            for case in ("empty", "conflict", "rejected", "malformed", "wrong-task", "wrong-session", "nonzero",
                         "oversized-envelope", "oversized-output", "invalid-utf8"):
                self.run_case(case, "rejected", "fixture answer")
            self.verify_preflight_rejections()
            self.verify_replay()
            self.shutdown()
            success_receipt = {"cases": self.rows, "base": str(self.base),
                               "preflight": self.preflight,
                               "actual_provider_launches": len(self.tasks), "replay_launches": 0,
                               "natural_daemon_shutdown": self.closed, "signals_sent": 0}
            if not self.finalize(True):
                raise RuntimeError("completed contributor acceptance artifacts could not be cleaned")
            write_json(self.output / "success.json", success_receipt, replace=True)
        except BaseException as error:
            self._cleanup_failed_run(error)
            raise


def main():
    parser = argparse.ArgumentParser(prog='acceptance-contributor', )
    parser.add_argument("--source-root", default=str(REPOSITORY))
    parser.add_argument("--tools", help="retired; use --source-root to build owned fixtures")
    parser.add_argument("--pueue", required=True)
    parser.add_argument("--pueued", required=True)
    parser.add_argument("--output", required=True)
    args = parser.parse_args()
    if args.tools is not None:
        parser.error("--tools is retired; use --source-root to build owned fixture installations")
    ContributorAcceptance(args.source_root, args.pueue, args.pueued, args.output).run()


if __name__ == "__main__":
    main()
