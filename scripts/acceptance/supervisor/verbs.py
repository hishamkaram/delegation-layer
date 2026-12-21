"""Classify Pueue command receipts and check the allowed queue mutations."""

from scripts.acceptance.directories.policy import require


def supervisor_operation(argv):
    if argv[3:] == ["add", "--help"]:
        return "add-probe"
    if argv[3:] == ["enqueue", "--help"]:
        return "enqueue-probe"
    return argv[3]


def validate_mutations(verbs: list[str]) -> None:
    require(
        verbs.count("add") == 1 and verbs.count("enqueue") == 1 and
        verbs.count("add-probe") == 1 and verbs.count("enqueue-probe") == 1 and
        "parallel" not in verbs and "kill" not in verbs and "remove" not in verbs,
        "native mutation counts violated",
    )
