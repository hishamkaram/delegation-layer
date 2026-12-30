"""Only a complete, known diagnostic makes a failed GitHub read worth repeating."""

import unittest

from scripts.release_verification.transport.failure import READ_ATTEMPTS, ReadFailure, read_failure, retry_delay


GET = b'Get "https://api.github.com/repos/owner/repo/git/blobs/abc?sig=private-canary": '
INTERRUPTED = (
    GET + b"EOF\n",
    GET + b"read tcp 10.0.0.1:51923->140.82.112.6:443: read: connection reset by peer\n",
    GET + b"dial tcp 140.82.112.6:443: i/o timeout\n",
    GET + b"dial tcp 140.82.112.6:443: connect: connection refused\n",
    GET + b"net/http: TLS handshake timeout\n",
    GET + b"proxyconnect tcp: dial tcp 127.0.0.1:3128: connect: connection refused\n",
    GET + b"http: server closed idle connection\n",
    GET + b"Service Unavailable\n",
    GET + b"Bad Gateway\n",
    b'Post "https://api.github.com/graphql": EOF\n',
    b"unexpected EOF\n",
    b"read tcp 10.0.0.1:51923->140.82.112.6:443: read: connection reset by peer\n",
    b"stream error: stream ID 3; INTERNAL_ERROR; received from peer\n",
    b"stream error: stream ID 1; CANCEL\n",
    b"http2: client connection lost\n",
    b'http2: server sent GOAWAY and closed the connection; LastStreamID=1, ErrCode=NO_ERROR, debug=""\n',
    b"error connecting to api.github.com\ncheck your internet connection or https://githubstatus.com\n",
)
FINAL = (
    b"",
    b"EOF\n",
    GET + b"tls: failed to verify certificate: x509: certificate signed by unknown authority\n",
    GET + b"tls: first record does not look like a TLS handshake\n",
    GET + b"stopped after 10 redirects\n",
    GET + b"Proxy Authentication Required\n",
    GET + b"Forbidden\n",
    GET + b"Too Many Requests\n",
    GET + b'net/http: invalid header field value for "Authorization"\n',
    GET + b"some future message\n",
    b"HTTP 502: Bad Gateway (https://api.github.com/a)\nmore\n",
    GET + b"EOF\nextra diagnostic\n",
    b"note\n" + GET + b"EOF\n",
    GET.replace(b"Get", b"Post") + b"EOF\n",
    GET.replace(b"https", b"http") + b"EOF\n",
    b"unexpected EOF while parsing\n",
    b"unexpected end of JSON input\n",
    b"invalid character '<' looking for beginning of value\n",
    b"error connecting to api.github.com\n",
    b"To get started with GitHub CLI, please run:  gh auth login\n",
)


class ReadFailureTests(unittest.TestCase):
    def test_interrupted_connections_are_transient_and_carry_no_private_text(self):
        for stderr in INTERRUPTED:
            with self.subTest(stderr=stderr):
                failure = read_failure(1, stderr)
                self.assertEqual(failure, ReadFailure("connection_error"))
                self.assertTrue(failure.transient)

    def test_every_other_diagnostic_is_final(self):
        for stderr in FINAL:
            with self.subTest(stderr=stderr):
                self.assertEqual(read_failure(1, stderr), ReadFailure("unrecognized_failure"))
        for code in (0, -9):
            with self.subTest(exit_code=code):
                self.assertFalse(read_failure(code, INTERRUPTED[0]).transient)

    def test_http_status_decides_between_transient_permanent_and_rate_limit(self):
        for stderr, expected in (
                (b"gh: Bad Gateway (HTTP 502)\n", ReadFailure("server_error", 502)),
                (b"gh: HTTP 503\n", ReadFailure("server_error", 503)),
                (b"HTTP 502: Bad Gateway (https://api.github.com/repos/owner/repo/releases)\n",
                 ReadFailure("server_error", 502)),
                (b"HTTP 503 (https://api.github.com/repos/owner/repo/releases)\n", ReadFailure("server_error", 503)),
                (b"HTTP 404: Not Found (https://api.github.com/repos/owner/repo/releases)\n",
                 ReadFailure("permanent_http_error", 404)),
                (b"gh: Not Found (HTTP 404)\n", ReadFailure("permanent_http_error", 404)),
                (b"gh: API rate limit exceeded (HTTP 403)\n", ReadFailure("rate_limit", 403))):
            with self.subTest(stderr=stderr):
                failure = read_failure(1, stderr)
                self.assertEqual((failure, failure.transient), (expected, expected.category == "server_error"))

    def test_delay_needs_a_transient_failure_an_attempt_and_time(self):
        transient, final = ReadFailure("connection_error"), ReadFailure("rate_limit", 429)
        self.assertEqual([retry_delay(transient, attempt, 60) for attempt in range(1, READ_ATTEMPTS + 1)],
                         [1, 2, None])
        self.assertIsNone(retry_delay(final, 1, 60))
        self.assertIsNone(retry_delay(transient, 2, 2))


if __name__ == "__main__":
    unittest.main()
