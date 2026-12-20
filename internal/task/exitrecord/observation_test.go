package exitrecord_test

import (
	"encoding/json"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/exitrecord"
	"github.com/hishamkaram/delegation-layer/internal/task/internal/sealfixture"
	"github.com/hishamkaram/delegation-layer/internal/task/predicateref"
	"github.com/hishamkaram/delegation-layer/internal/task/sealpredicate"
)

func TestSealRequiredExitObservation(t *testing.T) {
	seal := sealfixture.New(t, []byte("ok"))
	data, err := controlrecord.MarshalCanonical(seal)
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(data, &fields); err != nil {
		t.Fatal(err)
	}
	for _, value := range []string{"0", "9", "null", "absent"} {
		t.Run(value, func(t *testing.T) {
			fields["exit_code"] = json.RawMessage(value)
			if value == "absent" {
				delete(fields, "exit_code")
			}
			encoded, err := json.Marshal(fields)
			if err != nil {
				t.Fatal(err)
			}
			checkExitObservation(t, encoded, value)
		})
	}
}

func checkExitObservation(t *testing.T, encoded []byte, value string) {
	t.Helper()
	var decoded exitrecord.ProviderExitRecord
	err := controlrecord.DecodeStrict(encoded, &decoded)
	if value == "null" || value == "absent" {
		if err == nil {
			t.Fatal("missing exit observation became zero")
		}
		return
	}
	if err != nil {
		t.Fatal(err)
	}
	if validateErr := exitrecord.ValidateProviderExitRecord(&decoded); validateErr != nil {
		t.Fatal(validateErr)
	}
	decision, err := sealpredicate.EvaluateRegisteredPredicate(predicateref.FixturePredicateRef(), &decoded)
	if err != nil {
		t.Fatal(err)
	}
	want := task.VerdictCommitted
	if value == "9" {
		want = task.VerdictRejected
	}
	if decision.Verdict != want {
		t.Fatalf("verdict %s, want %s", decision.Verdict, want)
	}
}
