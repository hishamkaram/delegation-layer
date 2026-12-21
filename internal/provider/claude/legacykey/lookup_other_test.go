//go:build !darwin

package legacykey

import (
	"testing"

	clenv "github.com/hishamkaram/delegation-layer/internal/provider/claude/environment"
)

func TestLegacyAPIKeyAbsenceIsOptionalOutsideDarwin(t *testing.T) {
	if err := inspectLegacyAPIKeyAbsence(clenv.Profile{}); err != nil {
		t.Fatalf("optional legacy check failed: %v", err)
	}
	if result := inspect(clenv.Profile{}); !result.Verified || result.Err != nil {
		t.Fatalf("optional legacy check was not treated as absent: %+v", result)
	}
}
