"""Match immutable task history and write-once versioned closure memos."""

from scripts.acceptance.lifetime.policy import GO_INT_MAX
from pathlib import Path
import re
from scripts.acceptance.evidence.files import read_json
from scripts.acceptance.directories.policy import require
from scripts.acceptance.tasks.publication import snapshot
from scripts.acceptance.evidence.validation import AcceptanceFailure
from scripts.acceptance.evidence.validation import _hex_digest
from scripts.acceptance.lifetime.identity import MAX_LIFETIME_LAUNCHES
from scripts.acceptance.lifetime.identity import _lifetime_launch_sequence


# Mutating maintenance owners may add a derived, write-once closure memo to a
# closed task. It is never task history: every canonical record must stay
# byte-identical, and every record and absence a memo binds must match them.
# Each schema version owns its own memo name, so an upgraded binary may add its
# version's memo beside one an earlier binary wrote; neither is rewritten.
# taskdir's closureMemo.validate owns the memo shape; v1 and v2 differ only in
# their schema version and name.
CLOSURE_MEMO = re.compile(r"lifetime/closure-verified\.v([1-9][0-9]*)\.json")
CLOSURE_MEMO_FIELDS = frozenset({
    "schema_version", "root_id", "task_id", "kind", "reference", "reference_sha256", "records", "absent"})
CLOSURE_MEMO_RECORD_FIELDS = frozenset({"name", "sha256"})
# closureMemoEligible: never-started closures are excluded.
CLOSURE_MEMO_KINDS = frozenset({
    "registered-native", "registered-recovered", "legacy-previous-boot", "unregistered-recovered"})
# closureMemoPreparedRecords as name -> optional.
CLOSURE_MEMO_PREPARED_RECORDS = {
    "brief.md": False, "task.json": False, "meta.json": False, "submit.json": True, "provider.start": True}
CLOSURE_MEMO_LIFETIME_DIRECTORY = "lifetime"
CLOSURE_MEMO_LIFETIME_RECORDS = (
    "intent.json", "registration.json", "worker.json", "worker-wait.json", "terminated.json")
CLOSURE_MEMO_MAX_RECORDS = (
    MAX_LIFETIME_LAUNCHES + len(CLOSURE_MEMO_PREPARED_RECORDS) + len(CLOSURE_MEMO_LIFETIME_RECORDS))


def _split_closure_memos(entries: dict[str, dict[str, object]]) -> dict[str, dict[str, object]]:
    return {name: entries.pop(name) for name in list(entries) if CLOSURE_MEMO.fullmatch(name)}


def _closure_memo_bindable(name: object) -> bool:
    """Mirror closureMemoBindable: a prepared record or one lifetime evidence name."""
    if not isinstance(name, str):
        return False
    if name in CLOSURE_MEMO_PREPARED_RECORDS:
        return True
    directory, separator, base = name.rpartition("/")
    if separator == "" or directory != CLOSURE_MEMO_LIFETIME_DIRECTORY:
        return False
    if base in CLOSURE_MEMO_LIFETIME_RECORDS:
        return True
    try:
        return _lifetime_launch_sequence("task", base) is not None
    except AcceptanceFailure:
        # A malformed launch-shaped name is not bindable, as in Go.
        return False


def _closure_memo_entries(records: object, message: str) -> list[tuple[str, object]]:
    """Return each record's (name, sha256) after the exact-shape and count checks."""
    if not isinstance(records, list) or not 1 <= len(records) <= CLOSURE_MEMO_MAX_RECORDS:
        raise RuntimeError(message + " (closure memo record count or shape is invalid)")
    entries: list[tuple[str, object]] = []
    for entry in records:
        if not isinstance(entry, dict) or set(entry) != CLOSURE_MEMO_RECORD_FIELDS or \
                not isinstance(entry["name"], str):
            raise RuntimeError(message + " (closure memo record count or shape is invalid)")
        entries.append((entry["name"], entry["sha256"]))
    return entries


def validate_closure_memo(record: object, *, version: int, root_id: str, task_id: str, message: str) -> None:
    """Mirror taskdir's DecodeStrict plus closureMemo.validate for one memo version."""
    if not isinstance(record, dict) or set(record) != CLOSURE_MEMO_FIELDS:
        raise RuntimeError(message + " (closure memo fields are invalid)")
    schema_version = record["schema_version"]
    # Go decodes schema_version as int64; the file name alone bounds nothing.
    require(type(schema_version) is int and schema_version == version and version <= GO_INT_MAX and
            record["root_id"] == root_id and record["task_id"] == task_id and
            isinstance(record["kind"], str) and record["kind"] in CLOSURE_MEMO_KINDS,
            message + " (closure memo names another task or version)")
    reference = record["reference"]
    reference_digest = record["reference_sha256"]
    require(isinstance(reference, str) and _hex_digest(reference_digest),
            message + " (closure memo reference is invalid)")
    entries = _closure_memo_entries(record["records"], message)
    names = [name for name, _ in entries]
    require(all(earlier < later for earlier, later in zip(names, names[1:])) and
            all(_closure_memo_bindable(name) and _hex_digest(digest) for name, digest in entries),
            message + " (closure memo records are invalid)")
    require((reference, reference_digest) in entries, message + " (closure memo reference is not bound)")
    absent = record["absent"]
    if not isinstance(absent, list) or not all(isinstance(name, str) for name in absent):
        raise RuntimeError(message + " (closure memo absences are invalid)")
    require(all(earlier < later for earlier, later in zip(absent, absent[1:])) and
            all(_closure_memo_bindable(name) and name not in names for name in absent),
            message + " (closure memo absences are invalid)")
    bound = set(names)
    absences = set(absent)
    lifetime = [CLOSURE_MEMO_LIFETIME_DIRECTORY + "/" + name for name in CLOSURE_MEMO_LIFETIME_RECORDS]
    require(all(name in bound or (optional and name in absences)
                for name, optional in CLOSURE_MEMO_PREPARED_RECORDS.items()) and
            all(name in bound or name in absences for name in lifetime),
            message + " (closure memo does not cover the proof records)")


class ClosureMemoLedger:
    """Owns the first-seen bytes of every closure memo across comparison stages.

    The committed history snapshot stays the immutable baseline. A memo may
    first appear at any stage, but once seen it is write-once evidence: every
    later stage must still hold it with byte-identical contents.
    """

    def __init__(self) -> None:
        self._first_seen: dict[str, dict[str, object]] = {}

    def observe(self, memos: dict[str, dict[str, object]], message: str) -> None:
        require(all(memos.get(name) == entry for name, entry in self._first_seen.items()),
                message + " (closure memo rewritten)")
        for name, entry in memos.items():
            self._first_seen.setdefault(name, dict(entry))


def require_committed_history(
        directory: Path, history: dict[str, dict[str, object]], memo_ledger: ClosureMemoLedger,
        message: str) -> None:
    current = snapshot(directory)
    memos = _split_closure_memos(current)
    baseline = dict(history)
    baseline_memos = _split_closure_memos(baseline)
    require(current == baseline, message)
    require(all(memos.get(name) == entry for name, entry in baseline_memos.items()),
            message + " (closure memo rewritten)")
    memo_ledger.observe(memos, message)
    if not memos:
        return
    root_id = read_json(directory / "task.json").get("root_id")
    require(isinstance(root_id, str), message + " (task root identity is invalid)")
    for name in memos:
        named = CLOSURE_MEMO.fullmatch(name)
        if named is None:
            raise RuntimeError(message + " (closure memo name is invalid)")
        record = read_json(directory / name)
        validate_closure_memo(record, version=int(named.group(1)), root_id=root_id,
                              task_id=directory.name, message=message)
        bound = [entry["name"] for entry in record["records"]]
        digests = [entry["sha256"] for entry in record["records"]]
        require(all(item in current and current[item]["sha256"] == digest for item, digest in zip(bound, digests)),
                message + " (closure memo does not bind current records)")
        require(all(item not in current for item in record["absent"]),
                message + " (closure memo absence contradicts current records)")
