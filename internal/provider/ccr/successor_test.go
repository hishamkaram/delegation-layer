package ccr

import (
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/config"
	"github.com/hishamkaram/delegation-layer/internal/predicate"
	providercandidate "github.com/hishamkaram/delegation-layer/internal/provider/candidate"
	ccrcontinuation "github.com/hishamkaram/delegation-layer/internal/provider/ccr/continuation"
	ccrcontract "github.com/hishamkaram/delegation-layer/internal/provider/ccr/contract"
	ccrcredential "github.com/hishamkaram/delegation-layer/internal/provider/ccr/credential"
	"github.com/hishamkaram/delegation-layer/internal/provider/ccr/internal/credentialfixture"
	"github.com/hishamkaram/delegation-layer/internal/provider/ccr/internal/launchfixture"
	"github.com/hishamkaram/delegation-layer/internal/provider/ccr/internal/requestfixture"
	providerpermission "github.com/hishamkaram/delegation-layer/internal/provider/permission"
	providerprofile "github.com/hishamkaram/delegation-layer/internal/provider/profile"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskmeta "github.com/hishamkaram/delegation-layer/internal/task/metarecord"
	"github.com/hishamkaram/delegation-layer/internal/task/predicateref"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
)

var successorModes = []string{config.ModeReadOnly, config.ModeWorkspaceWrite}

// successorRequest is a continuation of a recorded CCR session with an explicit
// model, in a workspace holding an inert ccr executable.
func successorRequest(t *testing.T, mode string) taskspec.TaskRecord {
	t.Helper()
	directory, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(directory, "ccr"), []byte("fixture"), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", directory)
	t.Setenv("PATH", directory)
	request := requestfixture.Request()
	request.CanonicalCwd, request.Mode, request.RequestedConfig.Permission = directory, mode, mode
	request.PriorSession = &taskspec.PriorSession{Provider: ccrcontract.Provider, ConversationID: "recorded-session", PredecessorTaskID: strings.Repeat("c", 32)}
	return request
}

func successorMeta(request taskspec.TaskRecord, reference predicateref.PredicateRef) taskmeta.MetaRecord {
	return taskmeta.MetaRecord{
		Predicate:   reference,
		Environment: []string{"HOME=" + request.CanonicalCwd, "PATH=" + request.CanonicalCwd}, EnvironmentRecorded: true,
	}
}

func TestSuccessorCandidateSelectsCurrentPredicateOfTheSameLaunchShape(t *testing.T) {
	for _, mode := range successorModes {
		for _, source := range []struct {
			route  bool
			target predicateref.PredicateRef
		}{{true, ccrcontract.Reference(mode)}, {false, ccrcontract.ModeledReference(mode)}} {
			for _, reference := range []predicateref.PredicateRef{ccrcontract.PreAttributionReference(mode, source.route), ccrcontract.ScopedReference(mode, source.route)} {
				t.Run(mode+"/"+reference.Version, func(t *testing.T) {
					requireSuccessorSelectsTarget(t, successorRequest(t, mode), reference, source.target, source.route)
				})
			}
		}
	}
}

// requireSuccessorSelectsTarget prepares the successor and the reconstruction
// of a record stored under reference. The successor carries target and keeps the
// recorded launch shape, while its launch and inspection come from the caller's
// environment like a fresh admission selecting target; the reconstruction keeps
// reference and its recorded launch.
func requireSuccessorSelectsTarget(t *testing.T, request taskspec.TaskRecord, reference, target predicateref.PredicateRef, route bool) {
	t.Helper()
	meta := successorMeta(request, reference)
	successor, err := PrepareSuccessorCandidate(request, meta, os.Environ())
	if err != nil {
		t.Fatal(err)
	}
	reconstructed, err := PrepareExistingCandidate(request, meta, os.Environ())
	if err != nil {
		t.Fatal(err)
	}
	fresh, err := PrepareCandidate(request, os.Environ())
	if err != nil {
		t.Fatal(err)
	}
	got, err := successor.Finalize(launchfixture.RouteFacts(t, successor, route), time.Now())
	if err != nil {
		t.Fatalf("recorded capability was refused: %v", err)
	}
	want, err := reconstructed.Finalize(launchfixture.RouteFacts(t, reconstructed, route), time.Now())
	if err != nil {
		t.Fatal(err)
	}
	callerLaunch, err := fresh.Finalize(launchfixture.RouteFacts(t, fresh, route), time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if !got.Plan.Predicate.Equal(target) || !want.Plan.Predicate.Equal(reference) || !callerLaunch.Plan.Predicate.Equal(target) {
		t.Fatalf("successor predicate %+v (want %+v), reconstruction %+v (want %+v)", got.Plan.Predicate, target, want.Plan.Predicate, reference)
	}
	requireSameLaunch(t, got, callerLaunch)
	requireLaunchShape(t, got.Plan.Arguments, request.RequestedConfig.Model, route)
	if !slices.Equal(want.Plan.Environment, meta.Environment) || !slices.Equal(want.Plan.Arguments, got.Plan.Arguments) {
		t.Errorf("reconstruction did not keep its recorded launch: env=%q argv=%q", want.Plan.Environment, want.Plan.Arguments)
	}
	if inspectionDigest(t, successor) != inspectionDigest(t, fresh) {
		t.Error("successor runtime inspection differs from the caller's")
	}
	// The recorded launch decides the shape: a removed required route flag is
	// refused, and an added unused one keeps the modeled launch.
	launchfixture.RequireOppositeRouteCapability(t, "successor", successor, got, route)
}

// inspectionDigest identifies the supervised inspection definition, whose
// projection function cannot be compared directly.
func inspectionDigest(t *testing.T, candidate providercandidate.ProfileCandidate) string {
	t.Helper()
	_, digest, err := candidate.Inspection.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	return digest
}

func requireSameLaunch(t *testing.T, got, want providerprofile.PreparedProfile) {
	t.Helper()
	got.Plan.Predicate, want.Plan.Predicate = predicateref.PredicateRef{}, predicateref.PredicateRef{}
	if !reflect.DeepEqual(got.Plan, want.Plan) || !reflect.DeepEqual(got.Effective, want.Effective) || !slices.Equal(got.WritableRoots, want.WritableRoots) {
		t.Errorf("launch differs beyond the predicate:\ngot=%+v\nwant=%+v", got, want)
	}
}

func requireLaunchShape(t *testing.T, arguments []string, model string, route bool) {
	t.Helper()
	routePrefix := []string{"launch", "--resume-route"}
	modeledPrefix := []string{"launch", "--model", model, "--auth-mode", "provider-only"}
	switch {
	case route && (!slices.Equal(arguments[:min(len(arguments), 2)], routePrefix) || slices.Contains(arguments, "--model")):
		t.Errorf("route-preserving launch lost --resume-route or forwarded a model: %q", arguments)
	case !route && !slices.Equal(arguments[:min(len(arguments), 5)], modeledPrefix):
		t.Errorf("modeled launch lost its explicit model and provider-only auth: %q", arguments)
	}
}

func TestSuccessorCandidateKeepsPredecessorContinuationValidator(t *testing.T) {
	for _, mode := range successorModes {
		for _, route := range []bool{true, false} {
			reference := ccrcontract.PreAttributionReference(mode, route)
			t.Run(mode+"/"+reference.Version, func(t *testing.T) {
				predecessor := successorRequest(t, mode)
				predecessor.PriorSession = nil
				successor := predecessor
				successor.RequestedConfig.Model = "changed-alias"
				err := ccrcontinuation.Validate(predecessor, taskmeta.MetaRecord{Predicate: reference}, successor)
				if route && !errors.Is(err, providerpermission.ErrUnsupportedOption) {
					t.Errorf("route-preserving predecessor model change error=%v, want %v", err, providerpermission.ErrUnsupportedOption)
				}
				if !route && err != nil {
					t.Errorf("modeled predecessor refused its allowed override: %v", err)
				}
			})
		}
	}
}

// TestSuccessorCandidateLeavesEveryOtherRecordAsReconstructed pairs each stored
// predicate that is not an exact v4 or v5 reference with the reconstruction of the
// same record: finalized under every capability proof, the successor must
// produce the same predicate and arguments or the same error. Its launch
// environment is the caller's, covered by scope_test.go.
func TestSuccessorCandidateLeavesEveryOtherRecordAsReconstructed(t *testing.T) {
	for _, mode := range successorModes {
		altered := ccrcontract.PreAttributionReference(mode, true)
		altered.SHA256 = strings.Repeat("0", 64)
		cases := map[string]predicateref.PredicateRef{
			"current route":     ccrcontract.Reference(mode),
			"current modeled":   ccrcontract.ModeledReference(mode),
			"v3 route":          ccrcontract.PreCredentialReference(mode, true),
			"v3 modeled":        ccrcontract.PreCredentialReference(mode, false),
			"v2":                ccrcontract.PreviousReference(mode),
			"v1":                ccrcontract.HistoricalReference(mode),
			"altered v4 digest": altered,
			"zero":              {},
		}
		for name, reference := range cases {
			t.Run(mode+"/"+name, func(t *testing.T) {
				request := successorRequest(t, mode)
				requireSuccessorMatchesReconstruction(t, request, successorMeta(request, reference))
			})
		}
	}
}

// capabilityProofs are the launch-help projections a candidate can finalize
// under: both route capabilities and the legacy form without native facts.
var capabilityProofs = []func(*testing.T, providercandidate.ProfileCandidate) json.RawMessage{
	func(t *testing.T, c providercandidate.ProfileCandidate) json.RawMessage {
		return launchfixture.RouteFacts(t, c, true)
	},
	func(t *testing.T, c providercandidate.ProfileCandidate) json.RawMessage {
		return launchfixture.RouteFacts(t, c, false)
	},
	launchfixture.LegacyFacts,
}

// requireSuccessorMatchesReconstruction requires the successor of meta to fail
// like its reconstruction, or to finalize to the same predicate and arguments
// under every capability proof.
func requireSuccessorMatchesReconstruction(t *testing.T, request taskspec.TaskRecord, meta taskmeta.MetaRecord) {
	t.Helper()
	reconstructed, existingErr := PrepareExistingCandidate(request, meta, os.Environ())
	successor, successorErr := PrepareSuccessorCandidate(request, meta, os.Environ())
	if (existingErr == nil) != (successorErr == nil) || (existingErr != nil && existingErr.Error() != successorErr.Error()) {
		t.Fatalf("successor error=%v, reconstruction error=%v", successorErr, existingErr)
	}
	if existingErr != nil {
		return
	}
	for _, facts := range capabilityProofs {
		want, wantErr := reconstructed.Finalize(facts(t, reconstructed), time.Now())
		got, gotErr := successor.Finalize(facts(t, successor), time.Now())
		if (wantErr == nil) != (gotErr == nil) || !got.Plan.Predicate.Equal(want.Plan.Predicate) || !slices.Equal(got.Plan.Arguments, want.Plan.Arguments) {
			t.Errorf("successor finalized %+v err=%v, reconstruction %+v err=%v", got.Plan.Predicate, gotErr, want.Plan.Predicate, wantErr)
		}
	}
}

// TestSuccessorTargetsClassifyCredentialFailure keeps the credential wrapper on
// every predicate a v4 continuation can use: the frozen source and its current
// target both turn an empty exit-77 stream into authentication-unavailable.
func TestSuccessorTargetsClassifyCredentialFailure(t *testing.T) {
	registered := Registration().Interpreters
	for _, mode := range successorModes {
		for _, route := range []bool{true, false} {
			target, _ := ccrcontinuation.CurrentOutputReference(mode, ccrcontract.PreAttributionReference(mode, route))
			for _, reference := range []predicateref.PredicateRef{ccrcontract.PreAttributionReference(mode, route), ccrcontract.ScopedReference(mode, route), target} {
				t.Run(mode+"/"+reference.Version, func(t *testing.T) {
					index := slices.IndexFunc(registered, func(i predicate.Interpreter) bool { return i.Reference().Equal(reference) })
					if index < 0 {
						t.Fatalf("%+v is not registered", reference)
					}
					input, raw := credentialfixture.Input(t, reference, 77, "", "private native diagnostic")
					result, err := registered[index].Evaluate(input, raw, io.Discard)
					if err != nil || result.Verdict != task.VerdictRejected || result.Refusal != ccrcredential.RefusalAuthenticationUnavailable {
						t.Fatalf("credential failure = %+v, %v", result, err)
					}
				})
			}
		}
	}
}

func TestSuccessorCandidateRequiresRecordedEnvironment(t *testing.T) {
	request := successorRequest(t, config.ModeReadOnly)
	provided, _, _ := selectedCCREnvironment(t)
	if _, err := PrepareSuccessorCandidate(request, taskmeta.MetaRecord{Predicate: ccrcontract.PreAttributionReference(config.ModeReadOnly, true)}, provided); !errors.Is(err, taskfault.ErrIdentityMismatch) {
		t.Fatalf("unrecorded environment error=%v, want %v", err, taskfault.ErrIdentityMismatch)
	}
}

func TestSuccessorCandidateDoesNotModifyThePredecessorRecord(t *testing.T) {
	request := successorRequest(t, config.ModeWorkspaceWrite)
	meta := successorMeta(request, ccrcontract.PreAttributionReference(config.ModeWorkspaceWrite, false))
	before := meta
	before.Environment = slices.Clone(meta.Environment)
	if _, err := PrepareSuccessorCandidate(request, meta, os.Environ()); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(before, meta) {
		t.Errorf("predecessor record changed:\nbefore=%+v\nafter=%+v", before, meta)
	}
}
