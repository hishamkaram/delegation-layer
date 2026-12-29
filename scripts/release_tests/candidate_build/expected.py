"""Exact output names and decoy environment variables for candidate builds."""

from scripts.release_tests.candidate_build import fixtures as support
from scripts.release_verification.candidate.inventory import expected_inventory


PAYLOAD_NAMES = sorted([path for path, _kind, _os, _arch in expected_inventory(support.VERSION)]
                        + ["candidate-manifest.json"])


# The random part of a temporary name has no hyphen, so it never looks like this credential.
DECOY_CREDENTIAL = "decoy-credential"
DECOY_VARIABLES = {"GITHUB_TOKEN": DECOY_CREDENTIAL, "GH_TOKEN": DECOY_CREDENTIAL, "NODE_AUTH_TOKEN": DECOY_CREDENTIAL,
                   "HOMEBREW_TAP_TOKEN": DECOY_CREDENTIAL, "NPM_TOKEN": DECOY_CREDENTIAL, "GOFLAGS": "-buildvcs=false",
                   "DELEGATION_LAYER_REPOSITORY": "attacker/fork"}
