package claude

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	providercandidate "github.com/hishamkaram/delegation-layer/internal/provider/candidate"
	clcontract "github.com/hishamkaram/delegation-layer/internal/provider/claude/contract"
	clenv "github.com/hishamkaram/delegation-layer/internal/provider/claude/environment"
	clidentity "github.com/hishamkaram/delegation-layer/internal/provider/claude/identity"
	clrequestfixture "github.com/hishamkaram/delegation-layer/internal/provider/claude/internal/requestfixture"
	clrevisionfixture "github.com/hishamkaram/delegation-layer/internal/provider/claude/internal/revisionfixture"
	providerprofile "github.com/hishamkaram/delegation-layer/internal/provider/profile"
	effectivepolicy "github.com/hishamkaram/delegation-layer/internal/task/effective"
	taskmeta "github.com/hishamkaram/delegation-layer/internal/task/metarecord"
	"github.com/hishamkaram/delegation-layer/internal/task/predicateref"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
)

const successorPredecessorTask = "0123456789abcdef0123456789abcdef"

// successorFixture is the admitted native record of a predecessor and the
// continuation request built from it. Only the stored predicate varies.
type successorFixture struct {
	request taskspec.TaskRecord
	meta    taskmeta.MetaRecord
}

func newSuccessorFixture(t *testing.T, mode string) successorFixture {
	t.Helper()
	directory, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(directory, "claude"), []byte("fixture"), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", directory)
	t.Setenv("PATH", directory)
	request := clrequestfixture.Request()
	request.CanonicalCwd, request.Mode, request.RequestedConfig.Permission = directory, mode, mode
	session, err := clidentity.FreshSessionID(request.RootID, successorPredecessorTask)
	if err != nil {
		t.Fatal(err)
	}
	request.PriorSession = &taskspec.PriorSession{Provider: clcontract.Provider, ConversationID: session, PredecessorTaskID: successorPredecessorTask}
	candidate, err := PrepareCandidate(request, os.Environ())
	if err != nil {
		t.Fatal(err)
	}
	admitted := requireStaticAdmission(t, candidate)
	return successorFixture{request: request, meta: taskmeta.MetaRecord{
		EffectiveConfig: admitted.Effective, RuntimePreflightSHA256: admitted.RuntimePreflightSHA256,
		Environment: slices.Clone(admitted.Plan.Environment), EnvironmentRecorded: true, Predicate: admitted.Plan.Predicate,
	}}
}

func (f successorFixture) admit(t *testing.T, prepare providercandidate.PrepareExistingCandidate, reference predicateref.PredicateRef, environment []string) providerprofile.PreparedProfile {
	t.Helper()
	meta := f.meta
	meta.Predicate = reference
	candidate, err := prepare(f.request, meta, environment)
	if err != nil {
		t.Fatal(err)
	}
	return requireStaticAdmission(t, candidate)
}

// eligibleSuccessorSources are the exact print predicates the current
// predicate of the same mode corrects: pre-attribution, the retained unscoped
// and scoped revisions, and the frozen projection revision.
func eligibleSuccessorSources(mode string) []predicateref.PredicateRef {
	return []predicateref.PredicateRef{clcontract.PreAttributionReferenceForMode(mode), clcontract.UnscopedReference(mode), clcontract.ScopedReference(mode), clcontract.ProjectionReference(mode)}
}

// TestSuccessorCandidateSelectsCurrentPredicateUnderCallerPreparation pairs
// each correctable stored predicate with the reconstruction of the same
// record: reconstruction keeps the source predicate and the record's own
// launch, while the successor is exactly the current admission under its
// caller.
func TestSuccessorCandidateSelectsCurrentPredicateUnderCallerPreparation(t *testing.T) {
	for _, mode := range []string{clcontract.Mode, clcontract.WorkspaceWriteMode} {
		fixture := newSuccessorFixture(t, mode)
		caller := newSuccessorCaller(t, "successor")
		fresh := freshCallerAdmission(t, fixture.request, caller)
		for _, source := range eligibleSuccessorSources(mode) {
			t.Run(mode+"/"+source.Version+"/"+source.SHA256[:8], func(t *testing.T) {
				successor := fixture.admit(t, PrepareSuccessorCandidate, source, caller.values)
				reconstructed := fixture.admit(t, PrepareExistingCandidate, source, os.Environ())
				if !successor.Plan.Predicate.Equal(clcontract.ReferenceForMode(mode)) {
					t.Errorf("successor predicate %+v, want %+v", successor.Plan.Predicate, clcontract.ReferenceForMode(mode))
				}
				if !reconstructed.Plan.Predicate.Equal(source) {
					t.Errorf("reconstruction predicate %+v, want its source %+v", reconstructed.Plan.Predicate, source)
				}
				requireSameAdmission(t, "successor", successor, fresh)
				if !slices.Equal(reconstructed.Plan.Environment, fixture.meta.Environment) || !slices.Equal(reconstructed.WritableRoots, fixture.meta.EffectiveConfig.Policy.WritableRoots) ||
					!effectivepolicy.CompareEffectiveConfigs(reconstructed.Effective, fixture.meta.EffectiveConfig) {
					t.Error("reconstruction did not keep the record's own launch environment, roots, and policy")
				}
			})
		}
	}
}

// TestOrdinarySuccessorOfInteractiveTaskUsesTheCurrentPrintPredicate covers
// turning the interactive mode off between turns: every retained interactive
// predicate describes the predecessor's protocol, never the print turn that
// follows it. Rebuilding a task under a predicate of the other mode is still
// refused.
func TestOrdinarySuccessorOfInteractiveTaskUsesTheCurrentPrintPredicate(t *testing.T) {
	for _, mode := range []string{clcontract.Mode, clcontract.WorkspaceWriteMode} {
		fixture := newSuccessorFixture(t, mode)
		caller := newSuccessorCaller(t, "successor")
		fresh := freshCallerAdmission(t, fixture.request, caller)
		for name, source := range map[string]predicateref.PredicateRef{
			"current":         clcontract.InteractionReference(mode),
			"authentication":  clcontract.AuthenticationInteractionReference(mode),
			"follow-up":       clcontract.FollowUpInteractionReference(mode),
			"advisory":        clcontract.AdvisoryInteractionReference(mode),
			"scoped":          clcontract.ScopedInteractionReference(mode),
			"unscoped":        clcontract.UnscopedInteractionReference(mode),
			"pre-attribution": clcontract.PreAttributionInteractionReference(mode),
			"previous":        clcontract.PreviousInteractionReference(mode),
			"historical":      clcontract.HistoricalInteractionReference(mode),
		} {
			t.Run(mode+"/"+name, func(t *testing.T) {
				requireSameAdmission(t, "ordinary successor", fixture.admit(t, PrepareSuccessorCandidate, source, caller.values), fresh)
				meta := fixture.meta
				meta.Predicate = source
				if _, err := PrepareExistingCandidate(fixture.request, meta, caller.values); !errors.Is(err, clcontract.ErrUnsupportedProfile) {
					t.Fatalf("reconstruction error=%v, want ErrUnsupportedProfile", err)
				}
			})
		}
	}
}

// TestInteractiveSuccessorTakesTheCurrentInteractiveProfile covers turning
// the interactive mode on, or keeping it, between turns: whatever judged the
// predecessor, the new turn is the caller's own current interactive admission.
func TestInteractiveSuccessorTakesTheCurrentInteractiveProfile(t *testing.T) {
	for _, mode := range []string{clcontract.Mode, clcontract.WorkspaceWriteMode} {
		fixture := newSuccessorFixture(t, mode)
		fixture.request.RequestedConfig.Interactive = true
		caller := newSuccessorCaller(t, "successor")
		fresh := freshCallerAdmission(t, fixture.request, caller)
		if !fresh.Plan.Predicate.Equal(clcontract.InteractionReference(mode)) || fresh.Interaction == nil {
			t.Fatalf("%s fresh interactive admission=%+v", mode, fresh.Plan.Predicate)
		}
		for name, source := range map[string]predicateref.PredicateRef{
			"ordinary":                 clcontract.ReferenceForMode(mode),
			"ordinary pre-attribution": clcontract.PreAttributionReferenceForMode(mode),
			"ordinary historical":      clcontract.HistoricalNativeReferenceForMode(mode),
			"interactive":              clcontract.InteractionReference(mode),
			"interactive retained":     clcontract.AuthenticationInteractionReference(mode),
			"interactive historical":   clcontract.HistoricalInteractionReference(mode),
		} {
			t.Run(mode+"/"+name, func(t *testing.T) {
				successor := fixture.admit(t, PrepareSuccessorCandidate, source, caller.values)
				if successor.Interaction == nil {
					t.Fatal("interactive successor has no live protocol")
				}
				requireSameAdmission(t, "interactive successor", successor, fresh)
			})
		}
	}
}

func TestSuccessorCandidateDoesNotModifyThePredecessorRecord(t *testing.T) {
	fixture := newSuccessorFixture(t, clcontract.WorkspaceWriteMode)
	fixture.meta.Predicate = clcontract.PreAttributionReferenceForMode(clcontract.WorkspaceWriteMode)
	before := fixture.meta
	before.Environment = slices.Clone(fixture.meta.Environment)
	encoded := canonicalRecord(t, fixture.meta)
	if _, err := PrepareSuccessorCandidate(fixture.request, fixture.meta, newSuccessorCaller(t, "successor").values); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(before, fixture.meta) || !bytes.Equal(encoded, canonicalRecord(t, fixture.meta)) {
		t.Error("predecessor record changed")
	}
}

// TestSuccessorCandidateLeavesEveryOtherRecordAsReconstructed pairs each
// refused or unrelated stored predicate with the reconstruction of the same
// record: the successor must reach the same eligibility and predicate, error
// included, while launching from its caller.
func TestSuccessorCandidateLeavesEveryOtherRecordAsReconstructed(t *testing.T) {
	for _, mode := range []string{clcontract.Mode, clcontract.WorkspaceWriteMode} {
		fixture := newSuccessorFixture(t, mode)
		caller := newSuccessorCaller(t, "successor")
		altered := clcontract.PreAttributionReferenceForMode(mode)
		altered.SHA256 = strings.Repeat("0", 64)
		alteredCurrent := clcontract.ReferenceForMode(mode)
		alteredCurrent.SHA256 = strings.Repeat("1", 64)
		cases := map[string]predicateref.PredicateRef{
			"current":                clcontract.ReferenceForMode(mode),
			"previous probe":         clcontract.PreviousNativeProbeReferenceForMode(mode),
			"historical":             clcontract.HistoricalNativeReferenceForMode(mode),
			"legacy native":          clcontract.LegacyNativeReferenceForMode(mode),
			"portable":               clcontract.LegacyPortableReferenceForMode(mode),
			"other mode interactive": clcontract.InteractionReference(clrevisionfixture.OtherMode(mode)),
			"other mode scoped":      clcontract.ScopedReference(clrevisionfixture.OtherMode(mode)),
			"altered digest":         altered,
			"altered current digest": alteredCurrent,
			"unknown":                {Adapter: clcontract.Provider, Mode: mode, Version: "native-permissions-v9", SHA256: strings.Repeat("2", 64)},
			"zero":                   {},
			"other mode unscoped":    clcontract.UnscopedReference(clrevisionfixture.OtherMode(mode)),
		}
		for name, source := range cases {
			t.Run(mode+"/"+name, func(t *testing.T) {
				meta := fixture.meta
				meta.Predicate = source
				requireSameCandidateOutcome(t, fixture.request, meta, caller)
			})
		}
		t.Run(mode+"/non-native profile", func(t *testing.T) {
			meta := fixture.meta
			policy := *meta.EffectiveConfig.Policy
			policy.ProfileRevision = clcontract.ProfileRevision
			meta.EffectiveConfig.Policy = &policy
			meta.Predicate = clcontract.PreAttributionReferenceForMode(mode)
			requireSameCandidateOutcome(t, fixture.request, meta, caller)
		})
	}
}

// requireSameCandidateOutcome requires the successor of meta under caller to
// reach the outcome and predicate of reconstructing meta under the same
// hermetic caller, and to prepare exactly what reconstructing the same record
// admitted under caller would.
func requireSameCandidateOutcome(t *testing.T, request taskspec.TaskRecord, meta taskmeta.MetaRecord, caller successorCaller) {
	t.Helper()
	reconstructed, existingErr := PrepareExistingCandidate(request, meta, caller.values)
	successor, successorErr := PrepareSuccessorCandidate(request, meta, caller.values)
	if (existingErr == nil) != (successorErr == nil) || (existingErr != nil && existingErr.Error() != successorErr.Error()) {
		t.Fatalf("successor error=%v, reconstruction error=%v", successorErr, existingErr)
	}
	if existingErr != nil {
		return
	}
	callerRecord, err := PrepareExistingCandidate(request, recordAdmittedUnder(t, meta, caller), caller.values)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(callerRecord.Inspection, successor.Inspection) || !slices.Equal(callerRecord.WritableRoots, successor.WritableRoots) ||
		(reconstructed.Admit == nil) != (successor.Admit == nil) {
		t.Fatal("successor candidate differs from the same record admitted under its caller")
	}
	if reconstructed.Admit == nil {
		return
	}
	want, wantErr := reconstructed.Admit()
	got, gotErr := successor.Admit()
	if wantErr != nil || gotErr != nil || !got.Plan.Predicate.Equal(want.Plan.Predicate) {
		t.Fatalf("successor admission predicate %+v err=%v, reconstructed %+v err=%v", got.Plan.Predicate, gotErr, want.Plan.Predicate, wantErr)
	}
}

// recordAdmittedUnder is meta as its own admission under caller would have
// saved it: the caller's filtered launch environment and writable roots.
func recordAdmittedUnder(t *testing.T, meta taskmeta.MetaRecord, caller successorCaller) taskmeta.MetaRecord {
	t.Helper()
	environment, err := clenv.PrepareNative(caller.values)
	if err != nil {
		t.Fatal(err)
	}
	record := meta
	record.Environment, record.EnvironmentRecorded = environment.Values, true
	if meta.EffectiveConfig.Policy != nil {
		policy := *meta.EffectiveConfig.Policy
		policy.WritableRoots = environment.WritableRoots
		record.EffectiveConfig.Policy = &policy
	}
	return record
}
