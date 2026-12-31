"""What one provider supplies to prove that a running turn read its guidance."""

from __future__ import annotations

from collections.abc import Callable, Mapping, Sequence
from dataclasses import dataclass

Event = Mapping[str, object]


@dataclass(frozen=True)
class Moment:
    """One point of a running turn at which guidance must arrive."""

    name: str
    brief: str


@dataclass(frozen=True)
class Evidence:
    """What one guided task left behind."""

    events: Sequence[Event]
    message_id: str
    payload: bytes
    word: str


@dataclass(frozen=True)
class Control:
    """The provider's moments, and how its own stream shows them.

    ``guidance`` may name ``{word}``, a random word that no brief contains.
    ``verify`` returns the receipt fields of one task, or raises.
    """

    permission: str
    moments: tuple[Moment, ...]
    guidance: str
    is_open: Callable[[Moment, Sequence[Event]], bool]
    is_over: Callable[[Sequence[Event]], bool]
    verify: Callable[[Moment, Evidence], dict[str, object]]
