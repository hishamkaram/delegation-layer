package signin

import (
	"errors"
	"strings"
	"testing"
	"testing/iotest"

	"github.com/hishamkaram/delegation-layer/internal/providerjson"
)

func TestRejectedReadsOnlyTheErrorCategory(t *testing.T) {
	for failure, want := range map[string]bool{
		`{"message":"m","codexErrorInfo":"unauthorized"}`:                                              true,
		`{"message":"m","codexErrorInfo":{"httpConnectionFailed":{"httpStatusCode":401}}}`:             true,
		`{"message":"m","codexErrorInfo":{"responseStreamConnectionFailed":{"httpStatusCode": 401 }}}`: true,
		`{"message":"m","codexErrorInfo":{"responseStreamDisconnected":{"httpStatusCode":401}}}`:       true,
		`{"message":"m","codexErrorInfo":{"responseTooManyFailedAttempts":{"httpStatusCode":401}}}`:    true,
		`{"message":"m","codexErrorInfo":{"httpConnectionFailed":{"httpStatusCode":403}}}`:             false,
		`{"message":"m","codexErrorInfo":{"httpConnectionFailed":{"httpStatusCode":null}}}`:            false,
		`{"message":"m","codexErrorInfo":{"httpConnectionFailed":{"httpStatusCode":"401"}}}`:           false,
		`{"message":"m","codexErrorInfo":{"futureCategory":{"httpStatusCode":401}}}`:                   false,
		`{"message":"m","codexErrorInfo":"usageLimitExceeded"}`:                                        false,
		`{"message":"unexpected status 401 Unauthorized","codexErrorInfo":null}`:                       false,
		`{"message":"unexpected status 401 Unauthorized"}`:                                             false,
		`null`: false,
		`{"codexErrorInfo":"unauthorized","codexErrorInfo":"unauthorized"}`: false,
	} {
		if got := Rejected(providerjson.Value{Reader: strings.NewReader(failure), End: int64(len(failure))}); got != want {
			t.Errorf("%s: rejected=%t, want %t", failure, got, want)
		}
	}
}

func TestMissingMatchesOnlyTheCompleteLine(t *testing.T) {
	const line = "Error: Not logged in. Run `codex login` or set CODEX_API_KEY."
	for name, test := range map[string]struct {
		stderr string
		want   bool
	}{
		"only line":         {line + "\n", true},
		"no final newline":  {line, true},
		"after other lines": {"warning: x\r\n" + line + "\r\nmore\n", true},
		"empty":             {"", false},
		"quoted":            {"the log said " + line + "\n", false},
		"followed by text":  {line + " extra\n", false},
		"after a long line": {strings.Repeat("x", 4096) + line + "\n", false},
		"before long text":  {line + strings.Repeat("x", 9000) + "\n", false},
	} {
		t.Run(name, func(t *testing.T) {
			got, err := Missing(iotest.HalfReader(strings.NewReader(test.stderr)))
			if err != nil || got != test.want {
				t.Fatalf("missing=%t err=%v, want %t", got, err, test.want)
			}
		})
	}
	readErr := errors.New("read failed")
	if _, err := Missing(iotest.ErrReader(readErr)); !errors.Is(err, readErr) {
		t.Fatalf("lost read error: %v", err)
	}
}
