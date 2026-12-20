package startup_test

import (
	"bytes"
	"errors"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	infrabinding "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/binding"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/bindingfixture"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/originfixture"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/startupfixture"
	infraorigin "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/origin"
	infraprotocol "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/protocol"
	infrastartup "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/startup"
)

func TestInitialOperationClosedSubjects(t *testing.T) {
	rootID := originfixture.OriginTestRootID
	for _, operation := range startupfixture.InitialOperationFixtures(t, rootID) {
		if err := operation.Validate(rootID); err != nil {
			t.Fatalf("valid operation refused: %+v: %v", operation, err)
		}
	}
	source, _ := bindingfixture.SavedBindingSourceFixture(t, infrabinding.SavedBindingTaskMetadata)
	source.RootID = rootID
	for _, operation := range []infrastartup.InitialOperation{
		{Kind: "unknown"},
		{Source: source},
		{Kind: infrastartup.InitialEnsureOwn, Source: source},
		{Kind: infrastartup.InitialRecoverSaved},
		{Kind: infrastartup.InitialPrepareContinuation},
	} {
		if err := operation.Validate(rootID); !errors.Is(err, infraorigin.ErrIdentity) {
			t.Fatalf("invalid union accepted: %+v: %v", operation, err)
		}
	}
	for _, operation := range startupfixture.InitialOperationFixtures(t, rootID)[3:] {
		if err := operation.Validate(strings.Repeat("f", 32)); !errors.Is(err, infraorigin.ErrIdentity) {
			t.Fatalf("wrong target accepted: %+v: %v", operation, err)
		}
	}
}

func TestInitialOperationStrictJSON(t *testing.T) {
	for _, data := range []string{
		`null`, `{}`, `{"kind":""}`, `{"kind":"unknown"}`, `{"kind":null}`,
		`{"kind":"migrate-own","extra":true}`, `{"kind":"migrate-own","source":null}`,
		`{"kind":"migrate-own","source":{}}`, `{"kind":"migrate-referenced","migration":{"root_id":"bad"}}`,
		`{"kind":"migrate-referenced"}`, `{"kind":"migrate-own","migration":{}}`,
	} {
		var operation infrastartup.InitialOperation
		if err := controlrecord.DecodeStrict([]byte(data), &operation); err == nil {
			t.Fatalf("invalid descriptor decoded: %s", data)
		}
	}
	for _, operation := range startupfixture.InitialOperationFixtures(t, originfixture.OriginTestRootID)[1:] {
		data, err := controlrecord.MarshalCanonical(operation)
		if err != nil {
			t.Fatal(err)
		}
		var decoded infrastartup.InitialOperation
		if err = controlrecord.DecodeStrict(data, &decoded); err != nil || decoded != operation {
			t.Fatalf("descriptor round trip: %s: %v", data, err)
		}
		if operation.Source == (infrabinding.SavedBindingSource{}) && bytes.Contains(data, []byte(`"source"`)) ||
			bytes.Contains(data, []byte(`"migration"`)) {
			t.Fatalf("zero subject was serialized: %s", data)
		}
	}
}

func TestStartupInitialOperationProtocol(t *testing.T) {
	for _, operation := range startupfixture.InitialOperationFixtures(t, originfixture.OriginTestRootID) {
		for _, protocol := range []int{1, 2, infraprotocol.RecordProtocolVersion, infraprotocol.RecordProtocolVersion + 1} {
			intent := startupfixture.StartupIntentFixture(t)
			intent.Inputs.Initial, intent.Protocol = operation, protocol
			digest, err := intent.Inputs.Digest()
			if err != nil {
				t.Fatal(err)
			}
			intent.InputsSHA256 = digest
			wantValid := protocol == infraprotocol.RecordProtocolVersion
			if err = intent.Validate(); (err == nil) != wantValid {
				t.Fatalf("protocol=%d operation=%+v valid=%t: %v", protocol, operation, wantValid, err)
			}
		}
	}
}
