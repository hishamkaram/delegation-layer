"""Execution evidence for the supervised provider."""

from __future__ import annotations

import unittest

from scripts.acceptance.supervisor.events import EXPECTED_EXECUTION_EVENTS, validate_execution_event_sequence


class NativeEventOracleTests(unittest.TestCase):
    def fake_events(self, names=None):
        if names is None:
            names = list(EXPECTED_EXECUTION_EVENTS)
        return [{"name": name, "sequence": index + 1} for index, name in enumerate(names)]

    def test_current_runner_events_are_accepted(self):
        events = self.fake_events()
        validate_execution_event_sequence([event["name"] for event in events])

    def test_missing_event_is_rejected(self):
        events = self.fake_events()[:-1]
        with self.assertRaises(RuntimeError):
            validate_execution_event_sequence([event["name"] for event in events])

    def test_duplicate_event_is_rejected(self):
        events = self.fake_events()
        events[-1]["name"] = events[-2]["name"]
        with self.assertRaises(RuntimeError):
            validate_execution_event_sequence([event["name"] for event in events])

    def test_reordered_authorization_events_are_rejected(self):
        events = self.fake_events()
        first = EXPECTED_EXECUTION_EVENTS.index("preflight-authorized")
        second = EXPECTED_EXECUTION_EVENTS.index("start-authorized")
        events[first], events[second] = events[second], events[first]
        with self.assertRaises(RuntimeError):
            validate_execution_event_sequence([event["name"] for event in events])

    def test_capture_pair_may_interleave_but_close_order_is_required(self):
        names = list(EXPECTED_EXECUTION_EVENTS)
        stdout_eof = names.index("stdout-eof")
        stderr_eof = names.index("stderr-eof")
        names[stdout_eof], names[stderr_eof] = names[stderr_eof], names[stdout_eof]
        validate_execution_event_sequence(names)

        names = list(EXPECTED_EXECUTION_EVENTS)
        stdout_eof = names.index("stdout-eof")
        stdout_close = names.index("stdout-raw-closed")
        names[stdout_eof], names[stdout_close] = names[stdout_close], names[stdout_eof]
        with self.assertRaises(RuntimeError):
            validate_execution_event_sequence(names)

    def test_deadline_event_is_rejected_even_with_the_success_set(self):
        names = list(EXPECTED_EXECUTION_EVENTS)
        names[names.index("timer-disarmed")] = "deadline-observed"
        with self.assertRaises(RuntimeError):
            validate_execution_event_sequence(names)
