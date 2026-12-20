package restart_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/restartfixture"
	infraorigin "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/origin"
	infrarestart "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/restart"
)

func TestRuntimeRestartReferenceCanonicalToken(t *testing.T) {
	const token = "v1:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa:7:bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb:cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc"
	expected := restartfixture.Reference()
	got, err := infrarestart.FormatRuntimeRestartReference(expected)
	if err != nil || got != token {
		t.Fatalf("canonical token changed: %q %v", got, err)
	}
	parsed, err := infrarestart.ParseRuntimeRestartReference(token)
	if err != nil || parsed != expected {
		t.Fatalf("canonical reference changed: %+v %v", parsed, err)
	}
	for _, value := range []string{
		"", token + ":extra", " " + token, strings.Replace(token, "v1:", "v2:", 1),
		strings.Replace(token, ":7:", ":07:", 1), strings.Replace(token, ":7:", ":+7:", 1),
		strings.Replace(token, ":7:", ":0:", 1), strings.Replace(token, ":7:", ":18446744073709551616:", 1),
		strings.Replace(token, strings.Repeat("b", 32), "foreign", 1), strings.Repeat("x", 155),
	} {
		if parsed, err = infrarestart.ParseRuntimeRestartReference(value); !errors.Is(err, infraorigin.ErrIdentity) || parsed != (infrarestart.RuntimeRestartReference{}) {
			t.Fatalf("noncanonical reference accepted: %+v %v", parsed, err)
		}
	}
}
