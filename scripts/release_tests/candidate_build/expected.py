"""Exact output names and decoy environment variables for candidate builds."""

from scripts.release_tests.candidate_build import fixtures as support
from scripts.release_verification.candidate.inventory import expected_inventory


PAYLOAD_NAMES = sorted([path for path, _kind, _os, _arch in expected_inventory(support.VERSION)]
                        + ["candidate-manifest.json"])


DECOY_VARIABLES = {"GITHUB_TOKEN": "decoy", "GH_TOKEN": "decoy", "NODE_AUTH_TOKEN": "decoy",
                   "HOMEBREW_TAP_TOKEN": "decoy", "NPM_TOKEN": "decoy", "GOFLAGS": "-buildvcs=false",
                   "DELEGATION_LAYER_REPOSITORY": "attacker/fork"}
