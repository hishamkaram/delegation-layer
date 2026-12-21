package startupfixture

import (
	"testing"

	infrastartup "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/startup"
)

func RefreshIntentDigest(t *testing.T, intent *infrastartup.StartupIntent) {
	t.Helper()
	digest, err := intent.Inputs.Digest()
	if err != nil {
		t.Fatal(err)
	}
	intent.InputsSHA256 = digest
	if err := intent.Validate(); err != nil {
		t.Fatal(err)
	}
}
