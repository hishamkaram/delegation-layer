"""Observe native file identities while the controlled fetch is live."""

import unittest
import json
import os
from pathlib import Path
import shutil
from types import SimpleNamespace
from unittest import mock
from scripts.acceptance.skill_routing.firstfetch import observation as fetch_observation
from scripts.acceptance.skill_routing import supervisor as routing_supervisor
import time
from scripts.acceptance.skill_routing import plugin_startup
from scripts.acceptance.skill_routing.tests.plugin.fixture import LiveCase


class FirstFetchLiveObservationTests(LiveCase):
    def test_actual_native_files_can_vanish_after_stable_capture_without_weakening_final_proof(self):
        self.observer.sample()
        with self.assertRaises(fetch_observation.FirstFetchObservationUnverified):
            self.verify()
        self.observer.sample()
        shutil.rmtree(self.fixture.plugin)
        # The old post-exit path really fails for this same filesystem/input state.
        with self.assertRaisesRegex(ValueError, "origin is unverified"):
            self.fixture.observe(self.fixture.loaded_events())
        snapshot = self.fixture.root / "first-fetch.json"
        observed = self.verify(snapshot=snapshot)
        self.assertTrue(observed["native_fetched_origin_verified"])
        self.assertTrue(observed["candidate_read"])
        self.assertEqual(self.fixture.replay(snapshot), observed)

    def test_two_samples_require_identical_bytes_file_identity_and_mtime(self):
        self.observer.sample()
        before = self.fixture.skill.stat()
        os.utime(self.fixture.skill, ns=(before.st_atime_ns, before.st_mtime_ns + 1))
        self.observer.sample()
        self.assertEqual(self.observer.observation.state, "pending")
        with self.assertRaises(fetch_observation.FirstFetchObservationUnverified):
            self.verify()
        self.observer.sample()
        self.assertTrue(self.verify()["native_fetched_origin_verified"])

    def test_equal_metadata_cannot_hide_replaced_inode_or_changed_bytes(self):
        for change in ("inode", "bytes"):
            helper = LiveCase()
            try:
                helper.setUp()
                fixture = helper.fixture
                helper.observer.sample()
                original = fixture.skill.stat()
                if change == "inode":
                    replacement = fixture.skill.with_name("replacement.md")
                    replacement.write_bytes(fixture.source.read_bytes())
                    os.utime(replacement, ns=(original.st_atime_ns, original.st_mtime_ns))
                    replacement.replace(fixture.skill)
                    self.assertNotEqual(fixture.skill.stat().st_ino, original.st_ino)
                else:
                    fixture.skill.write_bytes(b"!" + fixture.source.read_bytes()[1:])
                    os.utime(fixture.skill, ns=(original.st_atime_ns, original.st_mtime_ns))
                    self.assertEqual(fixture.skill.stat().st_ino, original.st_ino)
                helper.observer.sample()
                with self.subTest(change=change):
                    self.assertEqual(helper.observer.observation.state, "pending")
                    with self.assertRaises(fetch_observation.FirstFetchObservationUnverified):
                        helper.verify()
            finally:
                helper.doCleanups()

    def test_fresh_scratch_and_source_bounds_are_checked_before_enqueue(self):
        dirty = self.fixture.root / "nonempty-scratch"
        dirty.mkdir()
        existing = dirty / "existing.txt"
        existing.write_text("preserve")
        with self.assertRaises(fetch_observation.FirstFetchObservationUnverified) as failure:
            fetch_observation.FirstFetchObserver(self.fixture.transcript, dirty, self.fixture.source, self.fixture.controls)
        self.assertEqual(failure.exception.reason, "launch_scratch_unverified")
        self.assertEqual(existing.read_text(), "preserve")
        empty = self.fixture.root / "empty-scratch"
        empty.mkdir()
        with self.fixture.source.open("r+b") as stream:
            stream.truncate(plugin_startup.MAX_ARCHIVE_BYTES + 1)
        with self.assertRaises(fetch_observation.FirstFetchObservationUnverified) as failure:
            fetch_observation.FirstFetchObserver(self.fixture.transcript, empty, self.fixture.source, self.fixture.controls)
        self.assertEqual(failure.exception.reason, "source_changed")

    def test_loaded_final_files_cannot_substitute_for_a_missed_measurement_window(self):
        with self.assertRaises(fetch_observation.FirstFetchObservationUnverified) as failure:
            self.verify()
        self.assertEqual(failure.exception.reason, "window_unobserved")

    def test_missing_window_and_vanishing_unstable_files_are_never_reconstructed(self):
        self.observer.sample()
        shutil.rmtree(self.fixture.plugin)
        self.observer.sample()
        self.assertEqual(self.observer.observation.state, "invalid")
        with self.assertRaises(fetch_observation.FirstFetchObservationUnverified) as failure:
            self.verify()
        self.assertEqual(failure.exception.reason, "window_unobserved")

    def test_missing_marker_with_present_or_unsafe_root_is_invalid_evidence(self):
        self.fixture.marker.unlink()
        self.observer.sample()
        with self.assertRaises(fetch_observation.FirstFetchObservationUnverified) as failure:
            self.verify()
        self.assertEqual(failure.exception.reason, "native_evidence_invalid")
        helper = LiveCase()
        try:
            helper.setUp()
            shutil.rmtree(helper.fixture.plugin)
            helper.fixture.plugin.symlink_to(helper.fixture.root / "absent-target", target_is_directory=True)
            helper.observer.sample()
            self.assertEqual(helper.observer.observation.reason, "native_evidence_invalid")
        finally:
            helper.doCleanups()

        helper = LiveCase()
        try:
            helper.setUp()
            helper.fixture.marker.unlink()
            original_lstat = Path.lstat

            def unavailable_root_metadata(path):
                if path == helper.fixture.plugin:
                    raise PermissionError("controlled unreadable root metadata")
                return original_lstat(path)

            with mock.patch.object(Path, "lstat", unavailable_root_metadata):
                helper.observer.sample()
            self.assertEqual(helper.observer.observation.reason, "native_evidence_invalid")
        finally:
            helper.doCleanups()

    def test_missing_or_unreadable_launch_scratch_is_not_a_missing_executable(self):
        absent = self.fixture.root / "absent-scratch"
        with self.assertRaises(fetch_observation.FirstFetchObservationUnverified) as failure:
            fetch_observation.FirstFetchObserver(self.fixture.transcript, absent, self.fixture.source, self.fixture.controls)
        self.assertEqual(failure.exception.reason, "launch_scratch_unverified")

        empty = self.fixture.root / "unreadable-scratch"
        empty.mkdir()
        with mock.patch.object(Path, "iterdir", side_effect=PermissionError("controlled unreadable scratch")), \
                self.assertRaises(fetch_observation.FirstFetchObservationUnverified) as failure:
            fetch_observation.FirstFetchObserver(self.fixture.transcript, empty, self.fixture.source, self.fixture.controls)
        self.assertEqual(failure.exception.reason, "launch_scratch_unverified")

    def test_missing_prepared_source_is_reported_before_enqueue(self):
        empty = self.fixture.root / "fresh-enqueue-scratch"
        empty.mkdir()
        self.fixture.source.unlink()
        with self.assertRaises(fetch_observation.FirstFetchObservationUnverified) as failure:
            fetch_observation.FirstFetchObserver(self.fixture.transcript, empty, self.fixture.source, self.fixture.controls)
        self.assertEqual(failure.exception.reason, "source_changed")

    def test_existing_execute_poll_captures_before_done_removes_the_native_files(self):
        owner = object.__new__(routing_supervisor.AttemptSupervisor)
        owner.run = self.fixture.root
        queued = self.fixture.root / "queued"
        queued.mkdir()
        (queued / "stdout").write_text("7")
        owner.control = mock.Mock(return_value=SimpleNamespace(directory=queued))
        polls = 0

        def task_status():
            nonlocal polls
            polls += 1
            if polls == 3:
                shutil.rmtree(self.fixture.plugin)
                return {"Done": {"result": "Success"}}
            return "Running"

        owner.task_status = mock.Mock(side_effect=task_status)
        with mock.patch.object(time, "sleep"):
            result = owner.execute(["/installed/claude"], "controlled prompt", 10, on_progress=self.observer.sample)
        self.assertEqual(polls, 3)
        self.assertEqual(result, {"result": "Success"})
        self.assertFalse(self.fixture.plugin.exists())
        self.assertTrue(self.verify()["native_fetched_origin_verified"])

    def test_source_change_or_unsafe_outside_and_oversized_native_files_are_recorded(self):
        for unsafe in ("outside", "parent-symlink", "leaf-symlink", "directory", "oversized", "source"):
            helper = LiveCase()
            try:
                helper.setUp()
                fixture = helper.fixture
                if unsafe in {"outside", "parent-symlink"}:
                    outside = fixture.root / "outside-plugin"
                    fixture.plugin.rename(outside)
                    if unsafe == "outside":
                        fixture.plugin = outside
                        helper.emit(fixture.loaded_events())
                    else:
                        fixture.plugin.symlink_to(outside, target_is_directory=True)
                elif unsafe == "leaf-symlink":
                    fixture.skill.unlink()
                    fixture.skill.symlink_to(fixture.source)
                elif unsafe == "directory":
                    fixture.marker.unlink()
                    fixture.marker.mkdir()
                elif unsafe == "oversized":
                    fixture.skill.write_bytes(fixture.source.read_bytes() + b"x")
                else:
                    fixture.source.write_bytes(b"changed reviewed source")
                with self.subTest(unsafe=unsafe):
                    helper.capture()
                    self.assertEqual(helper.observer.observation.state, "invalid")
                    if unsafe == "source":
                        with self.assertRaises(fetch_observation.FirstFetchObservationUnverified) as failure:
                            helper.verify()
                        self.assertEqual(failure.exception.reason, "source_changed")
                    else:
                        with self.assertRaises(fetch_observation.FirstFetchObservationUnverified):
                            helper.verify()
            finally:
                helper.doCleanups()

    def test_partial_tail_is_pending_but_malformed_completed_records_and_bounds_are_invalid(self):
        first = self.fixture.events(loaded=True)[0]
        self.fixture.transcript.write_bytes(json.dumps(first).encode())
        self.capture()
        self.assertEqual(self.observer.observation.state, "pending")
        self.assertIsNone(self.observer.observation.sample)
        self.emit([first], b'{"type":')
        self.capture()
        self.assertEqual(self.observer.observation.state, "captured")
        self.emit(self.fixture.loaded_events())
        self.assertTrue(self.verify()["candidate_read"])
        for malformed in (b'{"broken":}\n', b"x" * (fetch_observation.MAX_FIRST_FETCH_PROGRESS_BYTES + 1)):
            fresh = self.fixture.root / ("empty-" + str(len(malformed)))
            fresh.mkdir()
            observer = fetch_observation.FirstFetchObserver(self.fixture.transcript, fresh, self.fixture.source,
                                                    self.fixture.controls)
            self.fixture.transcript.write_bytes(malformed)
            observer.sample()
            self.assertEqual(observer.observation.state, "invalid")

    def test_ambiguous_or_replaced_initialization_and_terminal_prefix_are_invalid(self):
        initial = self.fixture.loaded_events()
        self.observer.sample()
        changed = json.loads(json.dumps(initial))
        changed[0]["session_id"] = "different-root"
        self.emit(changed)
        self.observer.sample()
        self.assertEqual(self.observer.observation.state, "invalid")
        fresh = self.fixture.root / "another-empty"
        fresh.mkdir()
        observer = fetch_observation.FirstFetchObserver(self.fixture.transcript, fresh, self.fixture.source, self.fixture.controls)
        self.emit(initial + [initial[0]])
        observer.sample()
        self.assertEqual(observer.observation.state, "invalid")

    def test_terminal_prefix_cannot_be_replaced_even_when_identity_values_match(self):
        self.capture()
        self.fixture.transcript.write_bytes(b"\n" + self.fixture.transcript.read_bytes())
        with self.assertRaises(fetch_observation.FirstFetchObservationUnverified):
            self.verify()

    def test_stable_capture_does_not_replace_the_fresh_origin_check(self):
        self.fixture.marker.write_bytes(plugin_startup.origin_bytes("d" * 32))
        self.capture()
        with self.assertRaisesRegex(ValueError, "origin does not match"):
            self.verify()

    def test_stable_capture_does_not_replace_exact_skill_bytes(self):
        self.fixture.skill.write_bytes(b"different actual native bytes")
        self.capture()
        with self.assertRaisesRegex(ValueError, "match current source"):
            self.verify()

    def test_stable_capture_does_not_replace_hook_or_full_read_checks(self):
        self.capture()
        for events, error in ((self.fixture.events(loaded=True), "routing hook"),
                              (self.fixture.loaded_events()[:2], "successful candidate skill read")):
            self.emit(events)
            with self.assertRaisesRegex(ValueError, error):
                self.verify()


if __name__ == "__main__":
    unittest.main()
