"""Canonical verification block and human release text."""

from __future__ import annotations

from pathlib import Path
import sys
import unittest

if __package__ in (None, ""):
    sys.path.insert(0, str(Path(__file__).resolve().parents[4]))

from scripts.release_verification.candidate.inventory import payload_paths
from scripts.release_verification.publication.body import VERIFICATION_SUMMARY
from scripts.release_verification.publication.release import decide_release
from scripts.release_verification.publication.body import release_body
from scripts.release_verification.publication.body import release_body_matches
from scripts.release_verification.publication.body import release_text
from scripts.release_verification.publication.body import verification_block
from scripts.release_tests.publication.policy.fixture import VERSION, TGZ, payload_files, promotion_for, release, ContractCase


class VerificationBlockTests(ContractCase):
    CANONICAL = release_body(promotion_for())
    BLOCK = verification_block(CANONICAL)
    NOTES = "## What's Changed\n* Promote by @maintainer in #101\n"

    def test_block_holds_the_exact_canonical_body_in_the_collapsed_wrapper(self):
        self.assertEqual(self.BLOCK, "<details>\n<summary>Build verification details</summary>\n\n```text\n"
                         + self.CANONICAL + "\n```\n\n</details>\n")
        composed = release_text(self.NOTES, promotion_for())
        self.assertEqual(composed, self.NOTES.rstrip() + "\n\n" + self.BLOCK)
        self.assertTrue(release_body_matches(composed, self.CANONICAL))

    def test_legacy_body_and_any_human_prefix_before_one_exact_block_match(self):
        for body in (self.CANONICAL, "Notes\n" + self.BLOCK, "Edited\r\nnotes\r\n\r\n" + self.BLOCK,
                     "  # Title\n\n- one\n\n" + self.BLOCK):
            with self.subTest(body=body[:12]):
                self.assertTrue(release_body_matches(body, self.CANONICAL))

    def test_tampered_missing_truncated_duplicate_or_trailing_blocks_are_refused(self):
        other = release_body(promotion_for(payload_files(**{TGZ: b"other\n"})))
        digest = self.CANONICAL.split("\n")[6][:64]
        prefix = "Notes\n\n"
        bodies = {
            "missing": prefix.rstrip(), "block_only": self.BLOCK, "blank_prefix": " \n\t\n" + self.BLOCK,
            "other_candidate": prefix + verification_block(other),
            "one_digest": prefix + self.BLOCK.replace(digest, "8" * 64),
            "missing_final_newline": prefix + self.BLOCK.removesuffix("\n"),
            "truncated_footer": prefix + self.BLOCK.removesuffix("</details>\n"),
            "duplicate_opener": prefix + self.BLOCK + self.BLOCK,
            "duplicate_crlf_opener": f"<details>\r\n{VERIFICATION_SUMMARY}\r\n\r\n" + prefix + self.BLOCK,
            "text_after_footer": prefix + self.BLOCK + "more\n",
            "newline_after_footer": prefix + self.BLOCK + "\n",
            "bad_boundary": "Notes" + self.BLOCK,
            "verification_crlf": prefix + self.BLOCK.replace("\n", "\r\n"),
            "canonical_crlf": prefix + verification_block(self.CANONICAL.replace("\n", "\r\n")),
            "legacy_newline": self.CANONICAL + "\n",
            "other_summary": prefix + self.BLOCK.replace("Build verification", "Build Verification"),
            "other_fence": prefix + self.BLOCK.replace("```text", "```json"),
        }
        for label, body in bodies.items():
            with self.subTest(body=label):
                self.assertFalse(release_body_matches(body, self.CANONICAL))
                self.assertCode("candidate_release_body_mismatch", decide_release, promotion=promotion_for(),
                                observed=release(*payload_paths(VERSION), body=body), resume_published=False)

    def test_untrusted_notes_must_be_non_blank_text_without_the_reserved_summary(self):
        for notes in (None, 7, b"notes", "", " \r\n\t", f"x\n{VERIFICATION_SUMMARY}\n"):
            with self.subTest(notes=notes):
                self.assertCode("candidate_release_notes_invalid", release_text, notes, promotion_for())
        composed = release_text("Line\r\nnext\r\n\r\n", promotion_for())
        self.assertEqual(composed, "Line\r\nnext\n\n" + self.BLOCK)


if __name__ == "__main__":
    unittest.main()
