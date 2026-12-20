package remoteexit

import (
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app/remotecommands"
)

func TestRemoteCacheDiagnosticPreservesSuccessfulCLIExit(t *testing.T) {
	if code := Code("dispatch", remotecommands.Report{Diagnostics: []string{"observation_cache_unavailable"}}, nil); code != 0 {
		t.Fatalf("optional cache diagnostic changed exit to %d", code)
	}
}
