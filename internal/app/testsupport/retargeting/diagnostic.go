package retargeting

import (
	"bytes"
	"errors"
	"os"
	"strings"
	"testing"

	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/pueue/recoveryfault"
	"github.com/hishamkaram/delegation-layer/internal/testutil/causeassert"
)

func RequirePendingCause(t *testing.T, err error) {
	t.Helper()
	var recovery *recoveryfault.PrivateRecoveryError
	causeassert.Require(t, "pending preparation refusal", err, queueprotocol.ErrPrivateSupervisorMigrationRequired, queueprotocol.ErrConfiguration, os.ErrNotExist)
	if !errors.As(err, &recovery) || recovery.ReasonCode != "transition_pending" {
		t.Fatalf("canonical pending preparation lost its refusal or original cause: %v", err)
	}
}

// A remains the installed saved transport after its daemon closes. A dated
// diagnostic may bind it once, rebind its staged endpoint once, and read status.
// These commands never authorize replacement of the immutable accepted target.
func RequireDiagnostic(t *testing.T, before, after []byte, diagnosticAt string) {
	t.Helper()
	if diagnosticAt == "" {
		t.Fatal("refusal omitted its dated diagnostic attempt")
	}
	suffix, unchanged := bytes.CutPrefix(after, before)
	if !unchanged {
		t.Fatalf("refusal changed the original command log: before=%q after=%q", before, after)
	}
	if !bytes.HasSuffix(suffix, []byte("\n")) {
		t.Fatalf("diagnostic command suffix is empty or unterminated: %q", suffix)
	}
	lines := strings.Split(string(suffix[:len(suffix)-1]), "\n")
	if len(lines) < 2 || len(lines) > 3 {
		t.Fatalf("diagnostic exceeded its saved-client probe bound: %q", suffix)
	}
	versions, statuses := 0, 0
	for _, line := range lines {
		switch line {
		case "A version":
			versions++
		case "A status":
			statuses++
		default:
			t.Fatalf("diagnostic issued an unacknowledged saved-client command: %q", line)
		}
	}
	if versions < 1 || versions > 2 || statuses != 1 {
		t.Fatalf("diagnostic did not retain one status and bounded version probes: %q", suffix)
	}
}

func RequireNoConfigStage(t *testing.T, privateBase string) {
	t.Helper()
	entries, err := os.ReadDir(privateBase)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), ".migration-pueue-") {
			t.Fatalf("diagnostic retained a temporary migration config: %s", entry.Name())
		}
	}
}
