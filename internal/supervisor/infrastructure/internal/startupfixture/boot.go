package startupfixture

import (
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/lifetime/bootid"
)

func OtherStableBoot(t *testing.T, current string) string {
	t.Helper()
	for _, candidate := range []string{
		"linux:11111111-2222-3333-4444-555555555555",
		"linux:22222222-3333-4444-5555-666666666666",
		"darwin:boot-session:11111111-2222-3333-4444-555555555555",
		"darwin:boot-session:22222222-3333-4444-5555-666666666666",
	} {
		if bootid.Compare(candidate, current) == bootid.Different {
			return candidate
		}
	}
	t.Fatal("current native boot has no comparable stable fixture")
	return ""
}
