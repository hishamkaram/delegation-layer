package startup_test

import (
	"bytes"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	infrabinding "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/binding"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/bindingfixture"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/originfixture"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/wirefixture"
	infrastartup "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/startup"
)

func TestUpgradePreflightBirthHasNoOperationSubjects(t *testing.T) {
	initial := infrastartup.InitialOperation{Kind: infrastartup.InitialUpgradePreflight}
	if err := initial.Validate(originfixture.OriginTestRootID); err != nil {
		t.Fatal(err)
	}
	data, err := controlrecord.MarshalCanonical(initial)
	if err != nil || !bytes.Equal(data, []byte("{\"kind\":\"upgrade-preflight\"}\n")) {
		t.Fatalf("passive birth descriptor changed its independent golden: %q %v", data, err)
	}
	source, _ := bindingfixture.SavedBindingSourceFixture(t, infrabinding.SavedBindingTaskMetadata)
	initial.Source = source
	if err := initial.Validate(originfixture.OriginTestRootID); err == nil {
		t.Fatal("preflight accepted a saved-task subject")
	}
	initial.Source = infrabinding.SavedBindingSource{}
	initial.RestartFrom = infrastartup.StartupReference{Sequence: 1, Epoch: originfixture.OriginTestRootID, IntentSHA256: wirefixture.OwnerWireDigest}
	if err := initial.Validate(originfixture.OriginTestRootID); err == nil {
		t.Fatal("preflight accepted a restart subject")
	}
	for _, data := range []string{`{"kind":"upgrade-preflight","action":"upgrade-prepare"}`, `{"kind":"upgrade-preflight","operation_id":"upgrade-v1:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"}`, `{"kind":"upgrade-preflight","restart_from":{"sequence":0,"epoch":"","intent_sha256":""}}`, `{"kind":"upgrade-preflight","source":{"root_id":"","kind":"","owner_id":"","record_id":"","binding_sha256":""}}`} {
		if err := controlrecord.DecodeStrict([]byte(data), &initial); err == nil {
			t.Fatal("preflight accepted concrete upgrade authority at birth")
		}
	}
}
