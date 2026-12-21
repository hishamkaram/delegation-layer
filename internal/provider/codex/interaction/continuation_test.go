package interaction_test

import (
	"errors"
	"os"
	"slices"
	"testing"

	exectransport "github.com/hishamkaram/delegation-layer/internal/execution/transport"
	"github.com/hishamkaram/delegation-layer/internal/provider/codex"
	cxcontract "github.com/hishamkaram/delegation-layer/internal/provider/codex/contract"
	cxinteraction "github.com/hishamkaram/delegation-layer/internal/provider/codex/interaction"
	cxfixture "github.com/hishamkaram/delegation-layer/internal/provider/codex/internal/evidencefixture"
	cxprofile "github.com/hishamkaram/delegation-layer/internal/provider/codex/internal/profilefixture"
	providernative "github.com/hishamkaram/delegation-layer/internal/provider/native"
	effectivepolicy "github.com/hishamkaram/delegation-layer/internal/task/effective"
	taskmeta "github.com/hishamkaram/delegation-layer/internal/task/metarecord"
	"github.com/hishamkaram/delegation-layer/internal/task/predicateref"
	tasksession "github.com/hishamkaram/delegation-layer/internal/task/session"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
)

func TestInteractiveContinuationBuildsFreshNativeProfile(t *testing.T) {
	request, now := cxprofile.Reconstruction(t)
	request.RequestedConfig.Interactive = true
	request.PriorSession = &taskspec.PriorSession{
		Provider: cxcontract.Provider, ConversationID: cxfixture.ThreadID, PredecessorTaskID: cxfixture.TaskID,
	}
	candidate, err := codex.PrepareCandidate(request, os.Environ())
	if err != nil {
		t.Fatal(err)
	}
	profile := cxprofile.Finalize(t, candidate, now)
	if !profile.Plan.Predicate.Equal(cxinteraction.CurrentReference(cxcontract.Mode)) {
		t.Fatalf("interactive predicate=%+v", profile.Plan.Predicate)
	}
	wantArguments := []string{"app-server", "--listen", "stdio://", "--enable", "default_mode_request_user_input"}
	if !slices.Equal(profile.Plan.Arguments, wantArguments) {
		t.Fatalf("interactive argv=%q want=%q", profile.Plan.Arguments, wantArguments)
	}
	if len(profile.Plan.OutputArtifacts) != 0 || profile.Plan.OutputWriterContract != "" || profile.Identity != nil {
		t.Fatalf("interactive profile retained noninteractive output/identity: %+v", profile.Plan)
	}
	if profile.Interaction == nil {
		t.Fatal("interactive profile has no interaction protocol")
	}
	protocol, err := profile.Interaction(tasksession.SessionExpectation{Required: true, ID: cxfixture.ThreadID}, nil)
	if err != nil {
		t.Fatal(err)
	}
	recordProtocol, ok := protocol.(exectransport.CurrentRecordInteractionProtocol)
	if !ok || !recordProtocol.UseRecordCapture() {
		t.Fatalf("interactive protocol is not the current record-capture protocol: %T", protocol)
	}
	if !hasCodexInterpreter(cxinteraction.CurrentReference(cxcontract.Mode)) {
		t.Fatal("current Codex interactive interpreter is not registered")
	}

	meta := taskmeta.MetaRecord{
		Predicate: predicateref.PredicateRef{Adapter: cxcontract.Provider, Mode: cxcontract.Mode, Version: cxcontract.PredicateVersion, SHA256: ""},
		EffectiveConfig: effectivepolicy.EffectiveConfig{
			Policy: &effectivepolicy.PolicyDetails{ProfileRevision: providernative.NativeProfileRevision},
		},
	}
	if _, err := codex.PrepareExistingCandidate(request, meta, os.Environ()); !errors.Is(err, cxcontract.ErrUnsupportedProfile) {
		t.Fatalf("noninteractive predecessor predicate was reused: %v", err)
	}
}

func hasCodexInterpreter(reference predicateref.PredicateRef) bool {
	for _, interpreter := range codex.Registration().Interpreters {
		if interpreter.Reference().Equal(reference) {
			return true
		}
	}
	return false
}
