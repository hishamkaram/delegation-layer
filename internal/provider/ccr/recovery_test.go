package ccr

import (
	"bytes"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/config"
	"github.com/hishamkaram/delegation-layer/internal/predicate"
	ccrcontract "github.com/hishamkaram/delegation-layer/internal/provider/ccr/contract"
	ccrcredential "github.com/hishamkaram/delegation-layer/internal/provider/ccr/credential"
	"github.com/hishamkaram/delegation-layer/internal/provider/ccr/internal/credentialfixture"
	"github.com/hishamkaram/delegation-layer/internal/task"
)

func TestCredentialFailurePreservesHistoricalInterpretationAndRecovery(t *testing.T) {
	registration := Registration()
	registry, err := predicate.New(registration.Interpreters...)
	if err != nil {
		t.Fatal(err)
	}
	old := ccrcontract.PreCredentialReference(config.ModeWorkspaceWrite, true)
	if old.SHA256 != "570f437fbc325941c7ea62d989d74f1c059b05206923978b7d5fb4ed0378e704" {
		t.Fatalf("published v3 contract changed: %+v", old)
	}
	interpreter, err := registry.Resolve(old)
	if err != nil {
		t.Fatal(err)
	}
	input, raw := credentialfixture.Input(t, old, 77, "", "credential unavailable")
	var answer bytes.Buffer
	previous, err := interpreter.Evaluate(input, raw, &answer)
	if err != nil || previous.Verdict != task.VerdictRejected || previous.Refusal == ccrcredential.RefusalAuthenticationUnavailable {
		t.Fatalf("historical interpretation changed: %+v, %v", previous, err)
	}
	recovery, err := registry.ResolveRecovery(old)
	if err != nil {
		t.Fatal(err)
	}
	result, err := recovery.Recover(input, raw, &answer)
	if err != nil || result.Refusal != ccrcredential.RefusalAuthenticationUnavailable || !input.Seal.Predicate.Equal(old) {
		t.Fatalf("credential recovery = %+v, %v", result, err)
	}
}
