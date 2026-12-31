package claude

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	exectransport "github.com/hishamkaram/delegation-layer/internal/execution/transport"
	clargs "github.com/hishamkaram/delegation-layer/internal/provider/claude/arguments"
	clcontract "github.com/hishamkaram/delegation-layer/internal/provider/claude/contract"
	clrequestfixture "github.com/hishamkaram/delegation-layer/internal/provider/claude/internal/requestfixture"
	providerfacts "github.com/hishamkaram/delegation-layer/internal/provider/facts"
	providernative "github.com/hishamkaram/delegation-layer/internal/provider/native"
	providerprofile "github.com/hishamkaram/delegation-layer/internal/provider/profile"
	effectivepolicy "github.com/hishamkaram/delegation-layer/internal/task/effective"
	taskmeta "github.com/hishamkaram/delegation-layer/internal/task/metarecord"
	"github.com/hishamkaram/delegation-layer/internal/task/predicateref"
	tasksession "github.com/hishamkaram/delegation-layer/internal/task/session"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
)

func TestInteractiveContinuationBuildsFreshNativeProfile(t *testing.T) {
	home := canonicalTempDir(t)
	workspace := canonicalTempDir(t)
	bin := t.TempDir()
	if writeErr := os.WriteFile(filepath.Join(bin, "claude"), []byte("claude fixture"), 0o700); writeErr != nil {
		t.Fatal(writeErr)
	}
	t.Setenv("HOME", home)
	t.Setenv("PATH", bin)

	request := clrequestfixture.Request()
	request.CanonicalCwd = workspace
	request.RequestedConfig.Interactive = true
	request.PriorSession = &taskspec.PriorSession{
		Provider: clcontract.Provider, ConversationID: "11111111-1111-4111-8111-111111111111",
		PredecessorTaskID: "abcdef0123456789abcdef0123456789",
	}
	profile := finalizedInteractiveProfile(t, request)
	assertInteractiveLaunch(t, request, profile)
	assertInteractiveProtocol(t, request, profile)
	assertNoninteractivePredecessorRejected(t, request)
}

func canonicalTempDir(t *testing.T) string {
	t.Helper()
	path, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return path
}

func finalizedInteractiveProfile(t *testing.T, request taskspec.TaskRecord) providerprofile.PreparedProfile {
	t.Helper()
	candidate, err := PrepareCandidate(request, os.Environ())
	if err != nil {
		t.Fatal(err)
	}
	facts, err := providerfacts.EncodeInspectionFacts(providerfacts.RuntimeFacts{
		Executable: candidate.Inspection.Executable,
		SHA256:     candidate.Inspection.ExecutableSHA256,
		Version:    "Claude fixture",
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	profile, err := candidate.Finalize(facts, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	return profile
}

func assertInteractiveLaunch(t *testing.T, request taskspec.TaskRecord, profile providerprofile.PreparedProfile) {
	t.Helper()
	if !profile.Plan.Predicate.Equal(clcontract.InteractionReference(clcontract.Mode)) {
		t.Fatalf("interactive predicate=%+v", profile.Plan.Predicate)
	}
	wantArguments, inputs, err := clargs.PrintArgumentsWithPermission(request, clargs.NativeDefaultPermission(clcontract.Mode), clcontract.InteractionReference(clcontract.Mode))
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(profile.Plan.Arguments, wantArguments) || len(inputs) != 0 || len(profile.Plan.InputFiles) != 0 {
		t.Fatalf("interactive launch contract argv=%q inputs=%+v want=%q", profile.Plan.Arguments, profile.Plan.InputFiles, wantArguments)
	}
	if strings.Contains(strings.Join(profile.Plan.Arguments, " "), "--input-format text") ||
		strings.Contains(strings.Join(profile.Plan.Arguments, " "), "--permission-prompts none") ||
		!slices.Contains(profile.Plan.Arguments, "--resume") {
		t.Fatalf("interactive profile reused noninteractive launch flags: %q", profile.Plan.Arguments)
	}
	if profile.Identity != nil || profile.Plan.OutputWriterContract != "" || len(profile.Plan.OutputArtifacts) != 0 {
		t.Fatalf("interactive profile retained noninteractive result plumbing: %+v", profile.Plan)
	}
}

func assertInteractiveProtocol(t *testing.T, request taskspec.TaskRecord, profile providerprofile.PreparedProfile) {
	t.Helper()
	if profile.Interaction == nil {
		t.Fatal("interactive profile has no interaction protocol")
	}
	protocol, err := profile.Interaction(tasksession.SessionExpectation{Required: true, ID: request.PriorSession.ConversationID}, nil)
	if err != nil {
		t.Fatal(err)
	}
	recordProtocol, ok := protocol.(exectransport.CurrentRecordInteractionProtocol)
	if !ok || !recordProtocol.UseRecordCapture() {
		t.Fatalf("interactive protocol is not the current record-capture protocol: %T", protocol)
	}
	if !hasClaudeInterpreter(clcontract.InteractionReference(clcontract.Mode)) {
		t.Fatal("current Claude interactive interpreter is not registered")
	}
}

func assertNoninteractivePredecessorRejected(t *testing.T, request taskspec.TaskRecord) {
	t.Helper()
	meta := taskmeta.MetaRecord{
		Predicate:       clcontract.ReferenceForMode(clcontract.Mode),
		EffectiveConfig: effectivepolicy.EffectiveConfig{Policy: &effectivepolicy.PolicyDetails{ProfileRevision: providernative.NativeProfileRevision}},
	}
	if _, err := PrepareExistingCandidate(request, meta, os.Environ()); !errors.Is(err, clcontract.ErrUnsupportedProfile) {
		t.Fatalf("noninteractive predecessor predicate was reused: %v", err)
	}
}

func hasClaudeInterpreter(reference predicateref.PredicateRef) bool {
	for _, interpreter := range Registration().Interpreters {
		if interpreter.Reference().Equal(reference) {
			return true
		}
	}
	return false
}
