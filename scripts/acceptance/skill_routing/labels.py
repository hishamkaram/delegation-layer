"""Validate nested queue labels against canonically closed roots."""

import re


def validate_nested_queue_roots(snapshot, root_ids):
    """Compare queue identities only with roots closed by the canonical validator."""
    if not isinstance(snapshot, dict) or not isinstance(snapshot.get("tasks"), dict):
        raise ValueError("private queue snapshot has invalid tasks")
    for row in snapshot["tasks"].values():
        if not isinstance(row, dict) or "label" not in row or not (row["label"] is None or isinstance(row["label"], str)):
            raise ValueError("private queue task label is invalid")
        label = row["label"]
        if label is None or not label.startswith(("delegate:", "delegation-inspection-")):
            continue
        match = re.fullmatch(
            r"delegate:([0-9a-f]{32}):[0-9a-f]{32}|delegation-inspection-([0-9a-f]{32})-[0-9a-f]{32}", label)
        if match is None or (match.group(1) or match.group(2)) not in root_ids:
            raise ValueError("private queue contains an unowned Delegate label")
