"""Exact Go-compatible JSON encoding."""

import unittest

from scripts.acceptance.evidence.encoding import canonical_go_json


class CanonicalEncodingTests(unittest.TestCase):
    def test_go_json_preserves_utf8_and_escapes_html_and_line_separators(self):
        value = '雪😀<&>\u2028\u2029"\\/\n'
        expected = ('"雪😀'.encode() +
                    b'\\u003c\\u0026\\u003e\\u2028\\u2029\\"\\\\/\\n"')
        self.assertEqual(canonical_go_json(value), expected + b"\n")
        self.assertEqual(canonical_go_json(value, newline=False), expected)


if __name__ == "__main__":
    unittest.main()
