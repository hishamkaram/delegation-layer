"""Causal order of provider execution evidence in a native acceptance run."""

from scripts.acceptance.directories.policy import require


# These events are emitted by execution.Run for one ordinary finite provider
# task. The stdout/stderr capture pairs may interleave, so the validator below
# checks their per-stream order while requiring every event exactly once.
EXPECTED_EXECUTION_EVENTS = (
    "start-permit-consumed", "timer-armed", "start-entry",
    "preflight-authorized", "start-authorized", "started",
    "parent-fds-closed", "started-receipt", "wait-completed",
    "stdout-eof", "stderr-eof", "stdout-raw-closed", "stderr-raw-closed",
    "completion-observed", "timer-disarmed", "sealed", "published",
)


def validate_execution_event_sequence(names):
    """Validate the exact runner ownership events and their causal order.

    The two capture goroutines are independent. Their eof/close events may
    therefore interleave, while each stream's eof must precede its close and
    both closes must precede completion. Requiring the closed set and these
    source-backed edges rejects missing, duplicate, extra, and reordered
    events without pretending the concurrent pair has a total order.
    """
    require(isinstance(names, list), "runner event names are not a list")
    require(all(isinstance(name, str) for name in names), "runner event name is not a string")
    expected = list(EXPECTED_EXECUTION_EVENTS)
    require(len(names) == len(expected), "runner emitted an unexpected event count")
    require(set(names) == set(expected), "runner emitted an unexpected or incomplete ownership event sequence")
    for name in expected:
        require(names.count(name) == 1, "missing or duplicate provider ownership event: " + name)
    positions = {name: names.index(name) for name in expected}

    def before(left, right):
        require(positions[left] < positions[right],
                "runner event order changed: %s must precede %s" % (left, right))

    for left, right in (
        ("start-permit-consumed", "timer-armed"),
        ("timer-armed", "start-entry"),
        ("start-entry", "preflight-authorized"),
        ("preflight-authorized", "start-authorized"),
        ("start-authorized", "started"),
        ("started", "parent-fds-closed"),
        ("parent-fds-closed", "started-receipt"),
        ("started", "wait-completed"),
        ("stdout-eof", "stdout-raw-closed"),
        ("stderr-eof", "stderr-raw-closed"),
        ("wait-completed", "completion-observed"),
        ("stdout-raw-closed", "completion-observed"),
        ("stderr-raw-closed", "completion-observed"),
        ("completion-observed", "timer-disarmed"),
        ("timer-disarmed", "sealed"),
        ("sealed", "published"),
    ):
        before(left, right)

    require("deadline-observed" not in names, "native acceptance budget expired")
    for name in ("wait-completed", "stdout-eof", "stderr-eof", "stdout-raw-closed", "stderr-raw-closed", "completion-observed", "timer-disarmed"):
        require(positions[name] < positions["sealed"], "provider sealed before " + name)
