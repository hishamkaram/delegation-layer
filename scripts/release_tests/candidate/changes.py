"""Controlled hosted metadata variations for refusal scenarios."""

from scripts.release_tests.candidate.hosted import FULL_SEQUENCE


BEFORE_DOWNLOAD = FULL_SEQUENCE[:-1]


_DELETE = object()


def setting(kind: str, *path_and_value):
    """A metadata edit: set ``replies[kind][path...] = value``; ``_DELETE`` removes the key."""
    *keys, last, value = path_and_value

    def change(replies):
        target = replies[kind]
        for key in keys:
            target = target[key]
        if value is _DELETE:
            del target[last]
        else:
            target[last] = value
    return change


def resized(delta: int):
    def change(replies):
        replies["artifact"]["size_in_bytes"] += delta
    return change
