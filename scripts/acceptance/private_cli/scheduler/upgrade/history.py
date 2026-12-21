"""Require exact public occurrence identities and paused-minute coverage."""

from scripts.acceptance.evidence.validation import require
from scripts.acceptance.private_cli.scheduler.occurrences import MINUTE_NS, Occurrence, identity, json_object, timestamp_ns
from scripts.acceptance.private_cli.scheduler.sequence import history_occurrences


def require_history_coverage(response: dict[str, object], rows: tuple[Occurrence, ...]) -> None:
    require(0 < len(rows) <= 256, "upgrade history occurrence inventory exceeded bound")
    observed = history_occurrences(response)
    expected = {row.task_id: row.due_ns for row in rows}
    require({identity(row.get("task_id")): timestamp_ns(row.get("due")) for row in observed} == expected
            and len(observed) == len(expected), "public history changed independent occurrence identities")
    history = json_object(response.get("schedule_history"))
    entries = history.get("entries")
    if not isinstance(entries, list):
        raise RuntimeError("public history omitted skip inventory")
    spans = [json_object(json_object(entry).get("skip")) for entry in entries
             if json_object(entry).get("kind") == "skip"]
    require(any(span.get("reason") == "paused" for span in spans), "public history omitted preserved paused coverage")
    dues = set(expected.values())
    require(max(dues) - min(dues) <= 256 * MINUTE_NS, "upgrade history gap inventory exceeded bound")
    for due in range(min(dues), max(dues) + 1, MINUTE_NS):
        if due not in dues:
            require(any(timestamp_ns(span.get("from")) < due <= timestamp_ns(span.get("to")) for span in spans),
                    "public history omitted a skipped historical minute")
