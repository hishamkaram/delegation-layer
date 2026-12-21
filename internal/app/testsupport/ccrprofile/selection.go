package ccrprofile

import (
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/config"
	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	providercandidate "github.com/hishamkaram/delegation-layer/internal/provider/candidate"
	"github.com/hishamkaram/delegation-layer/internal/provider/ccr"
	ccrcontract "github.com/hishamkaram/delegation-layer/internal/provider/ccr/contract"
	providerfacts "github.com/hishamkaram/delegation-layer/internal/provider/facts"
	"github.com/hishamkaram/delegation-layer/internal/task/predicateref"
)

// Previous selects the registered sealed v2 profile by
// its exact revision; recovery claims belong to the current targets.
func Previous(t *testing.T) predicateref.PredicateRef {
	t.Helper()
	for _, interpreter := range ccr.Registration().Interpreters {
		if reference := interpreter.Reference(); reference.Mode == config.ModeReadOnly && reference.Version == "ccr-foreground-v2" {
			return reference
		}
	}
	t.Fatal("CCR previous continuation predicate is not registered")
	return predicateref.PredicateRef{}
}

func Require(t *testing.T, entryPoint string, candidate providercandidate.ProfileCandidate, testCase Case) {
	t.Helper()
	if candidate.Finalize == nil {
		t.Fatalf("%s did not reconstruct the recorded CCR candidate", entryPoint)
	}
	facts, err := continuationCCRInspectionFacts(t, candidate, testCase.wantNative)
	if err != nil {
		t.Fatal(err)
	}
	profile, err := candidate.Finalize(facts, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if !profile.Plan.Predicate.Equal(testCase.Predicate) || !slices.Equal(profile.Plan.Arguments, testCase.wantArgv) {
		t.Fatalf("%s successor plan=%+v want predicate=%+v argv=%q", entryPoint, profile.Plan, testCase.Predicate, testCase.wantArgv)
	}
}

type Case struct {
	Name       string
	Predicate  predicateref.PredicateRef
	Model      string
	wantArgv   []string
	wantNative map[string]bool
}

func Cases(previous predicateref.PredicateRef) []Case {
	return []Case{
		{
			Name:       "v1 historical model override",
			Predicate:  ccrcontract.HistoricalReference(config.ModeReadOnly),
			Model:      "legacy-v1-alias",
			wantArgv:   ccrLegacyContinuationArguments("legacy-v1-alias"),
			wantNative: map[string]bool{"forwarded_flags_verified": true},
		},
		{
			Name:       "v2 historical model override",
			Predicate:  previous,
			Model:      "legacy-v2-alias",
			wantArgv:   ccrLegacyContinuationArguments("legacy-v2-alias"),
			wantNative: map[string]bool{"forwarded_flags_verified": true},
		},
		{
			Name:       "v3 keeps recorded route without override",
			Predicate:  ccrcontract.Reference(config.ModeReadOnly),
			Model:      "recorded-v3-alias",
			wantArgv:   ccrRouteContinuationArguments(),
			wantNative: map[string]bool{"resume_route": true},
		},
	}
}

func ccrLegacyContinuationArguments(model string) []string {
	return []string{"launch", "--model", model, "--auth-mode", "provider-only", "--print", "--permission-mode", "plan", "--", "--input-format", "text", "--output-format", "stream-json", "--verbose", "--permission-prompts", "none", "--resume", "recorded-session"}
}

func ccrRouteContinuationArguments() []string {
	return []string{"launch", "--resume-route", "--print", "--permission-mode", "plan", "--", "--input-format", "text", "--output-format", "stream-json", "--verbose", "--permission-prompts", "none", "--resume", "recorded-session"}
}

func continuationCCRInspectionFacts(t *testing.T, candidate providercandidate.ProfileCandidate, native map[string]bool) ([]byte, error) {
	t.Helper()
	if candidate.Inspection == nil {
		return nil, errors.New("CCR candidate has no inspection definition")
	}
	nativeBytes, err := controlrecord.MarshalCanonical(native)
	if err != nil {
		return nil, err
	}
	return providerfacts.EncodeInspectionFacts(providerfacts.RuntimeFacts{
		Executable: candidate.Inspection.Executable,
		SHA256:     candidate.Inspection.ExecutableSHA256,
		Version:    "fixture",
	}, nativeBytes)
}
