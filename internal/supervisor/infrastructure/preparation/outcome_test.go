package preparation

import (
	"bytes"
	"errors"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	infrabinding "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/binding"
	infradisposition "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/disposition"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/bindingfixture"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/originfixture"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/startupfixture"
	infralaunch "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/launch"
	infraorigin "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/origin"
	infrastartup "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/startup"
)

func preparationConditionFixtures() []infradisposition.PreparationCondition {
	return []infradisposition.PreparationCondition{
		infradisposition.PreparationOK, infradisposition.PreparationPending, infradisposition.PreparationBusy,
		infradisposition.PreparationIncompatible, infradisposition.PreparationRefused, infradisposition.PreparationFault, infradisposition.PreparationTimeout,
	}
}

func preparationOwnerFixture() infrastartup.StartupReference {
	return infrastartup.StartupReference{Sequence: 1, Epoch: originfixture.OriginTestRootID, IntentSHA256: strings.Repeat("a", 64)}
}

func TestPreparationOutcomeConditionsAndZero(t *testing.T) {
	for _, condition := range preparationConditionFixtures() {
		if err := (PreparationOutcome{Condition: condition}).Validate(); err != nil {
			t.Fatalf("known condition refused: %s: %v", condition, err)
		}
	}
	for _, outcome := range []PreparationOutcome{
		{Condition: "unknown"},
		{Startup: preparationOwnerFixture()},
		{Condition: infradisposition.PreparationOK, Startup: infrastartup.StartupReference{Sequence: 1}},
		{Condition: infradisposition.PreparationOK, Disposition: infradisposition.Disposition{Kind: "unknown"}},
		{Condition: infradisposition.PreparationFault, Failure: PreparationFailure{Causes: 1 << 31}},
	} {
		if err := outcome.Validate(); !errors.Is(err, infraorigin.ErrIdentity) {
			t.Fatalf("invalid outcome accepted: %+v: %v", outcome, err)
		}
	}
	zero := PreparationOutcome{}
	if err := zero.Validate(); err != nil {
		t.Fatal(err)
	}
	data, err := controlrecord.MarshalCanonical(zero)
	if err != nil || !bytes.Equal(data, []byte("{}\n")) {
		t.Fatalf("zero outcome is not canonical absence: %s: %v", data, err)
	}
	var decoded PreparationOutcome
	if err = controlrecord.DecodeStrict(data, &decoded); err != nil || decoded != zero {
		t.Fatalf("zero outcome round trip: %v", err)
	}
}

func TestPreparationOutcomeRetainsCompletedWorkWithLateFault(t *testing.T) {
	for _, condition := range []infradisposition.PreparationCondition{infradisposition.PreparationFault, infradisposition.PreparationTimeout} {
		for _, report := range manualMigrationReportFixtures()[:5] {
			outcome := PreparationOutcome{
				Condition: condition, Startup: preparationOwnerFixture(),
				Disposition: infradisposition.Disposition{Kind: infradisposition.DispositionStarted, Context: infralaunch.LaunchContextReference{SHA256: strings.Repeat("b", 64)}},
				Report:      report,
				Failure:     PreparationFailure{Causes: PreparationCauseDeadline, IndependentFault: true},
			}
			before := outcome
			if err := outcome.Validate(); err != nil || outcome != before {
				t.Fatalf("completed observation lost on late failure: %v", err)
			}
			data, err := controlrecord.MarshalCanonical(outcome)
			if err != nil {
				t.Fatal(err)
			}
			var decoded PreparationOutcome
			if err = controlrecord.DecodeStrict(data, &decoded); err != nil || decoded != before {
				t.Fatalf("late failure outcome round trip lost observation: %v", err)
			}
		}
	}
}

func TestPreparationOutcomeStrictJSON(t *testing.T) {
	for _, data := range []string{
		`null`, `{"condition":null}`, `{"condition":"fault","failure":null}`,
		`{"condition":"ok","migration_result":"completed"}`,
		`{"condition":"fault","failure":{"causes":1}}`,
		`{"condition":"ok","report":{"state":"migrated"}}`,
		`{"condition":"ok","extra":true}`,
	} {
		var outcome PreparationOutcome
		if err := controlrecord.DecodeStrict([]byte(data), &outcome); err == nil {
			t.Fatalf("invalid outcome representation decoded: %s", data)
		}
	}
	for _, data := range []string{
		`{"condition":"unknown"}`, `{"condition":"fault","failure":{"causes":2147483648,"independent_fault":false}}`,
		`{"condition":"fault","failure":{"causes":1,"reason":"unknown","independent_fault":false}}`,
		`{"condition":"ok","report":{"state":"unknown","legacy":"unknown","active":"unknown"}}`,
	} {
		var outcome PreparationOutcome
		if err := controlrecord.DecodeStrict([]byte(data), &outcome); err != nil {
			t.Fatalf("invalid semantic fixture did not decode structurally: %v", err)
		}
		if err := outcome.Validate(); !errors.Is(err, infraorigin.ErrIdentity) {
			t.Fatalf("unknown enum or cause accepted: %s: %v", data, err)
		}
	}
}

func TestPreparationRequestValidatedBeforeNormalization(t *testing.T) {
	owner := preparationOwnerFixture()
	for _, operation := range startupfixture.InitialOperationFixtures(t, originfixture.OriginTestRootID) {
		request := PreparationRequest{Operation: operation, InitialResultFor: owner}
		before := request
		normalized, err := request.Normalized(originfixture.OriginTestRootID, owner)
		if err != nil || request != before {
			t.Fatalf("valid request refused or mutated: %v", err)
		}
		want := operation
		if operation.Kind == infrastartup.InitialEnsureOwn {
			want = infrastartup.InitialOperation{}
		}
		if normalized.Operation != want || normalized.InitialResultFor != owner || normalized.Context != (infralaunch.LaunchContextReference{}) {
			t.Fatalf("normalization changed selection: %+v", normalized)
		}
	}
	source, _ := bindingfixture.SavedBindingSourceFixture(t, infrabinding.SavedBindingTaskMetadata)
	for _, request := range []PreparationRequest{
		{Operation: infrastartup.InitialOperation{Kind: infrastartup.InitialEnsureOwn, Source: source}},
		{Operation: infrastartup.InitialOperation{Kind: infrastartup.InitialRecoverSaved, Source: source}},
		{Context: infralaunch.LaunchContextReference{SHA256: "bad"}},
		{InitialResultFor: infrastartup.StartupReference{Sequence: 2, Epoch: owner.Epoch, IntentSHA256: owner.IntentSHA256}},
		{Operation: infrastartup.InitialOperation{Kind: "unknown"}},
	} {
		if _, err := request.Normalized(originfixture.OriginTestRootID, owner); !errors.Is(err, infraorigin.ErrIdentity) {
			t.Fatalf("invalid request normalized: %+v: %v", request, err)
		}
	}
	if err := (PreparationRequest{}).Validate(originfixture.OriginTestRootID, infrastartup.StartupReference{}); !errors.Is(err, infraorigin.ErrIdentity) {
		t.Fatalf("missing expected owner accepted: %v", err)
	}
}

func TestEstablishedOwnerClosedSelector(t *testing.T) {
	owner := preparationOwnerFixture()
	for _, established := range []EstablishedOwner{{Owner: owner}, {Owner: owner, InitialResultFor: owner}} {
		if err := established.Validate(); err != nil {
			t.Fatalf("valid established owner refused: %v", err)
		}
	}
	for _, established := range []EstablishedOwner{{}, {InitialResultFor: owner}, {
		Owner: owner, InitialResultFor: infrastartup.StartupReference{Sequence: 2, Epoch: owner.Epoch, IntentSHA256: owner.IntentSHA256},
	}} {
		if err := established.Validate(); !errors.Is(err, infraorigin.ErrIdentity) {
			t.Fatalf("invalid established selector accepted: %+v: %v", established, err)
		}
	}
}

func TestPreparationRequestZeroJSONAndStrictSelectors(t *testing.T) {
	data, err := controlrecord.MarshalCanonical(PreparationRequest{})
	if err != nil || !bytes.Equal(data, []byte("{}\n")) {
		t.Fatalf("default Own request bytes: %s: %v", data, err)
	}
	var request PreparationRequest
	if err = controlrecord.DecodeStrict(data, &request); err != nil || request != (PreparationRequest{}) {
		t.Fatalf("absent request fields changed default: %v", err)
	}

	if err = request.Validate(originfixture.OriginTestRootID, preparationOwnerFixture()); err != nil {
		t.Fatalf("default Own operation refused: %v", err)
	}
	for _, raw := range []string{
		`{"initial_result_for":null}`, `{"operation":null}`, `{"operation":{"kind":""}}`,
		`{"initial_result_for":{"sequence":1}}`, `{"context":null}`, `{"action":"ensure-own"}`,
	} {
		if err = controlrecord.DecodeStrict([]byte(raw), &request); err == nil {
			t.Fatalf("invalid request representation decoded: %s", raw)
		}
	}
}
