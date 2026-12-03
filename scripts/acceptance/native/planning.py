"""Validate a small structured plan and its exact-session checkpoint retention."""

from __future__ import annotations

import json
from decimal import Decimal, InvalidOperation

from scripts.acceptance.evidence.json_decoder import unique_object
from scripts.acceptance.evidence.validation import AcceptanceFailure
from scripts.acceptance.evidence.validation import require


REQUIREMENTS = ("read-only", "inspect-marker", "report-exact-marker")


def _reject_constant(_value: str) -> object:
    raise ValueError("non-standard JSON constant")


def _same_json(left: object, right: object) -> bool:
    """Object order is irrelevant; number values are exact, and bool is never a number."""
    # Both trees came from bounded JSON inputs. The local worklist has at
    # most one pair per parsed value and never consumes Python call depth.
    pending: list[tuple[object, object]] = [(left, right)]
    while pending:
        left, right = pending.pop()
        if type(left) is not type(right):
            return False
        if isinstance(left, dict) and isinstance(right, dict):
            if left.keys() != right.keys():
                return False
            pending.extend((value, right[key]) for key, value in left.items())
        elif isinstance(left, list) and isinstance(right, list):
            if len(left) != len(right):
                return False
            pending.extend(zip(left, right))
        elif left != right:
            return False
    return True


def verify_plan(payload: bytes, checkpoint: str, original: bytes | None = None) -> None:
    """Check transport/context retention, not general model planning quality."""
    require(len(payload) <= 8192, "planning answer exceeds the bounded JSON limit")
    try:
        value = json.loads(payload, object_pairs_hook=unique_object, parse_constant=_reject_constant,
                           parse_int=Decimal, parse_float=Decimal)
    except (AcceptanceFailure, UnicodeError, ValueError, InvalidOperation, RecursionError) as error:
        raise AcceptanceFailure("planning answer must be one bounded JSON object") from error
    if not isinstance(value, dict):
        raise AcceptanceFailure("planning answer must be one bounded JSON object")
    require({"checkpoint", "requirements", "plan"} <= set(value),
            "planning answer is missing required fields")
    # Additional fields are opaque and share the payload bound; they never
    # replace the independently expected checkpoint, requirements or steps.
    require(value.get("checkpoint") == checkpoint, "planning answer lost its exact checkpoint")
    require(value.get("requirements") == list(REQUIREMENTS), "planning answer lost its exact requirements")
    steps = value.get("plan")
    require(isinstance(steps, list) and 2 <= len(steps) <= 5 and
            all(isinstance(step, str) and step.strip() and len(step) <= 500 for step in steps),
            "planning answer must contain two to five bounded actionable steps")
    if original is not None:
        require(len(original) <= 8192, "sealed original plan exceeds the bounded JSON limit")
        try:
            before = json.loads(original, object_pairs_hook=unique_object, parse_constant=_reject_constant,
                                parse_int=Decimal, parse_float=Decimal)
        except (AcceptanceFailure, UnicodeError, ValueError, InvalidOperation, RecursionError) as error:
            raise AcceptanceFailure("sealed original planning answer is malformed") from error
        require(_same_json(value, before), "exact-session continuation changed its prior plan or checkpoint")
