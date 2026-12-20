package startupfixture

import (
	"testing"

	processidentity "github.com/hishamkaram/delegation-layer/internal/lifetime/process"
	infrastartup "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/startup"
)

// Keep negative fixtures domain-valid: malformed recognized native tokens test
// record shape, while these callers must reach the incarnation-refusal branch.
func DifferentProcess(t *testing.T, original infrastartup.ProcessIdentity) infrastartup.ProcessIdentity {
	t.Helper()
	token := "fixture-different-incarnation"
	if original.StartToken == token {
		token += "-other"
	}
	reference, err := processidentity.NewProcessRef(original.PID, token)
	if err != nil {
		t.Fatal(err)
	}
	actual, err := original.Reference()
	if err != nil {
		t.Fatal(err)
	}
	if same, compareErr := processidentity.SameProcess(actual, reference); compareErr != nil || same {
		t.Fatalf("negative fixture retained original incarnation: %v", compareErr)
	}
	return infrastartup.ProcessIdentity{PID: reference.PID(), StartToken: reference.StartToken()}
}
