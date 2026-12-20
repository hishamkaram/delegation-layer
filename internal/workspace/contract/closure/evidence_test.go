package closure_test

import (
	"testing"

	lifetimeclosure "github.com/hishamkaram/delegation-layer/internal/task/lifetime/closure"
	workspaceclosure "github.com/hishamkaram/delegation-layer/internal/workspace/contract/closure"
	"github.com/hishamkaram/delegation-layer/internal/workspace/contract/internal/operationfixture"
)

func TestValidateClosureEvidenceAcceptsOnlyCanonicalClosedShapes(t *testing.T) {
	digest := operationfixture.RepeatHex('3', 64)
	cases := []struct {
		name    string
		closure workspaceclosure.ClosureEvidence
		ran     bool
		valid   bool
	}{
		{name: "native termination and worker wait", closure: operationfixture.LaunchedClosure(), ran: true, valid: true},
		{name: "unlaunched", closure: workspaceclosure.ClosureEvidence{UnlaunchedSHA256: digest}, valid: true},
		{name: "unregistered recovered", closure: workspaceclosure.ClosureEvidence{Kind: lifetimeclosure.LifetimeClosureUnregisteredRecovered, WorkerWaitSHA256: digest}, valid: true},
		{name: "legacy previous boot", closure: workspaceclosure.ClosureEvidence{Kind: lifetimeclosure.LifetimeClosureLegacyPreviousBoot, TerminationSHA256: digest}, ran: true, valid: true},
		{name: "missing worker wait", closure: workspaceclosure.ClosureEvidence{TerminationSHA256: digest}},
		{name: "unlaunched with termination", closure: workspaceclosure.ClosureEvidence{UnlaunchedSHA256: digest, TerminationSHA256: digest}},
		{name: "unregistered with termination", closure: workspaceclosure.ClosureEvidence{Kind: lifetimeclosure.LifetimeClosureUnregisteredRecovered, WorkerWaitSHA256: digest, TerminationSHA256: digest}},
		{name: "legacy with worker wait", closure: workspaceclosure.ClosureEvidence{Kind: lifetimeclosure.LifetimeClosureLegacyPreviousBoot, TerminationSHA256: digest, WorkerWaitSHA256: digest}},
		{name: "open", closure: workspaceclosure.ClosureEvidence{Kind: lifetimeclosure.LifetimeClosureOpen, TerminationSHA256: digest, WorkerWaitSHA256: digest}},
		{name: "registered native", closure: workspaceclosure.ClosureEvidence{Kind: lifetimeclosure.LifetimeClosureRegisteredNative, TerminationSHA256: digest, WorkerWaitSHA256: digest}},
		{name: "registered recovered", closure: workspaceclosure.ClosureEvidence{Kind: lifetimeclosure.LifetimeClosureRegisteredRecovered, TerminationSHA256: digest, WorkerWaitSHA256: digest}},
		{name: "unknown", closure: workspaceclosure.ClosureEvidence{Kind: "closed", TerminationSHA256: digest, WorkerWaitSHA256: digest}},
		{name: "empty", closure: workspaceclosure.ClosureEvidence{}},
	}
	for _, testCase := range cases {
		ran, err := workspaceclosure.ValidateClosureEvidence(testCase.closure)
		if (err == nil) != testCase.valid || (testCase.valid && ran != testCase.ran) {
			t.Fatalf("%s: ran=%v err=%v, want ran=%v valid=%v", testCase.name, ran, err, testCase.ran, testCase.valid)
		}
	}
}
