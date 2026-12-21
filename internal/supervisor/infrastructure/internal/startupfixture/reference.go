package startupfixture

import (
	"testing"

	infrastartup "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/startup"
)

func SettlementReference(t *testing.T, intent infrastartup.StartupIntent) infrastartup.StartupReference {
	t.Helper()
	reference, err := infrastartup.ReferenceStartup(intent)
	if err != nil {
		t.Fatal(err)
	}
	return reference
}
