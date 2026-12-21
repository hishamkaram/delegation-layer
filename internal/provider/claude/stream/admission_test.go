package stream_test

import (
	"os"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/provider/claude"
	clcontract "github.com/hishamkaram/delegation-layer/internal/provider/claude/contract"
	clprofilefixture "github.com/hishamkaram/delegation-layer/internal/provider/claude/internal/profilefixture"
	clrequestfixture "github.com/hishamkaram/delegation-layer/internal/provider/claude/internal/requestfixture"
	"github.com/hishamkaram/delegation-layer/internal/provider/claude/stream"
	providerfacts "github.com/hishamkaram/delegation-layer/internal/provider/facts"
	providerprofile "github.com/hishamkaram/delegation-layer/internal/provider/profile"
	taskmeta "github.com/hishamkaram/delegation-layer/internal/task/metarecord"
	"github.com/hishamkaram/delegation-layer/internal/task/predicateref"
)

// interactiveProfileFor builds the interactive profile that launches a
// task admitted under reference: fresh preparation for the current revision,
// reconstruction from the recorded predicate for a retained one.
func interactiveProfileFor(t *testing.T, mode string, reference predicateref.PredicateRef) providerprofile.PreparedProfile {
	t.Helper()
	request := clrequestfixture.Request()
	request.CanonicalCwd, request.Mode, request.RequestedConfig.Permission = clprofilefixture.Environment(t), mode, mode
	request.RequestedConfig.Interactive = true
	fresh, err := claude.PrepareCandidate(request, os.Environ())
	if err != nil {
		t.Fatal(err)
	}
	facts, err := providerfacts.EncodeInspectionFacts(providerfacts.RuntimeFacts{Executable: fresh.Inspection.Executable, SHA256: fresh.Inspection.ExecutableSHA256}, nil)
	if err != nil {
		t.Fatal(err)
	}
	current, err := fresh.Finalize(facts, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	profile := current
	if !current.Plan.Predicate.Equal(reference) {
		existing, existingErr := claude.PrepareExistingCandidate(request, taskmeta.MetaRecord{Predicate: reference, EffectiveConfig: current.Effective, Environment: current.Plan.Environment, EnvironmentRecorded: true}, os.Environ())
		if existingErr != nil {
			t.Fatal(existingErr)
		}
		if profile, err = existing.Finalize(facts, time.Now()); err != nil {
			t.Fatal(err)
		}
	}
	if !profile.Plan.Predicate.Equal(reference) || profile.Interaction == nil {
		t.Fatalf("%s profile predicate=%+v interaction=%v", mode, profile.Plan.Predicate, profile.Interaction != nil)
	}
	return profile
}

// TestInteractiveRevisionsDifferOnlyInEndOfStreamSettlement pins the frozen
// interactive-v4 end-of-stream rule beside the strict rule of the retained
// interactive-v5 and interactive-v6 and the current interactive-v7, in both
// permission modes. Each revision is reached through its exact reference: the
// recorded profile reconstruction for the retained ones and fresh preparation
// for v7.
func TestInteractiveRevisionsDifferOnlyInEndOfStreamSettlement(t *testing.T) {
	for _, mode := range []string{clcontract.Mode, clcontract.WorkspaceWriteMode} {
		stream.RequireSettlement(t, mode, interactiveProfileFor)
	}
}

func TestCurrentLiveInteractionSettlesLiveShapedFollowUp(t *testing.T) {
	for _, mode := range []string{clcontract.Mode, clcontract.WorkspaceWriteMode} {
		profile := interactiveProfileFor(t, mode, clcontract.InteractionReference(mode))
		stream.RequireLiveFollowUp(t, mode, profile)
	}
}
