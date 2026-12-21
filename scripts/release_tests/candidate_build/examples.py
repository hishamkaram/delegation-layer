"""Shared input identities and refusal assertions for build rules."""

from scripts.release_verification.candidate_build import plan
from scripts.acceptance.evidence.source import VerificationError


COMMIT = "a1" * 20


BASE = "c3" * 20


REQUEST = plan.BuildRequest(version="0.1.37", commit=COMMIT, base_commit=BASE,
                            repository="hishamkaram/delegation-layer")


def refused(test, code, function, *arguments, **keywords):
    with test.assertRaises(VerificationError) as caught:
        function(*arguments, **keywords)
    test.assertEqual(caught.exception.code, code)
