package opencode

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	providercandidate "github.com/hishamkaram/delegation-layer/internal/provider/candidate"
	providerfacts "github.com/hishamkaram/delegation-layer/internal/provider/facts"
	acpprotocol "github.com/hishamkaram/delegation-layer/internal/provider/opencode/acp"
	oclaunch "github.com/hishamkaram/delegation-layer/internal/provider/opencode/launch"
	"github.com/hishamkaram/delegation-layer/internal/provider/opencode/nativemode"
	"github.com/hishamkaram/delegation-layer/internal/provider/opencode/runcontract"
	ocfixture "github.com/hishamkaram/delegation-layer/internal/provider/opencode/testsupport"
	providerprofile "github.com/hishamkaram/delegation-layer/internal/provider/profile"
	taskmeta "github.com/hishamkaram/delegation-layer/internal/task/metarecord"
	"github.com/hishamkaram/delegation-layer/internal/task/predicateref"
	tasksession "github.com/hishamkaram/delegation-layer/internal/task/session"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
)

const successorPredecessorTask = "0123456789abcdef0123456789abcdef"

// successorFixture is a continuation request and the admitted records of a
// predecessor under each dialect: a native run record and an ACP record.
type successorFixture struct {
	request taskspec.TaskRecord
	run     taskmeta.MetaRecord
	acp     taskmeta.MetaRecord
}

func newSuccessorFixture(t *testing.T, mode string, dialect oclaunch.Dialect) successorFixture {
	t.Helper()
	directory := installFixtureExecutable(t)
	request := ocfixture.ProfileRequest(mode)
	request.CanonicalCwd = directory
	request.PriorSession = &taskspec.PriorSession{Provider: oclaunch.Provider, ConversationID: ocfixture.Session, PredecessorTaskID: successorPredecessorTask}
	candidate, err := PrepareCandidate(request, os.Environ())
	if err != nil {
		t.Fatal(err)
	}
	admitted := requireStaticAdmission(t, candidate)
	run, _ := historicalRunRecord(t, request, dialect)
	// A recorded environment differs from the successor's ambient one, so the
	// successor must take it from the predecessor record.
	run.Environment = append(slices.Clone(run.Environment), "OPENCODE_CONFIG_DIR="+directory+"/recorded")
	slices.Sort(run.Environment)
	return successorFixture{request: request, run: run, acp: taskmeta.MetaRecord{
		EffectiveConfig: admitted.Effective, RuntimePreflightSHA256: admitted.RuntimePreflightSHA256,
		Environment: slices.Clone(admitted.Plan.Environment), EnvironmentRecorded: true, Predicate: admitted.Plan.Predicate,
	}}
}

func TestSuccessorOfRunPredecessorContinuesThroughACP(t *testing.T) {
	for _, dialect := range []oclaunch.Dialect{oclaunch.NativeV1, oclaunch.NativeV2} {
		for _, mode := range []string{oclaunch.ModeReadOnly, oclaunch.ModeWorkspaceWrite} {
			fixture := newSuccessorFixture(t, mode, dialect)
			for _, source := range []predicateref.PredicateRef{runcontract.HistoricalReferenceForMode(mode), runcontract.HistoricalCurrentReferenceForMode(mode), runcontract.HistoricalCurrentV4ReferenceForMode(mode), runcontract.ReferenceForMode(mode)} {
				t.Run(fmt.Sprintf("%d/%s/v%s", dialect, mode, source.Version), func(t *testing.T) {
					predecessor := fixture.run
					predecessor.Predicate = source
					requireACPSuccessor(t, fixture.request, predecessor, os.Environ())
					reconstructed, err := PrepareExistingCandidate(fixture.request, predecessor, os.Environ())
					if err != nil {
						t.Fatal(err)
					}
					if rebuilt := requireStaticAdmission(t, reconstructed); !rebuilt.Plan.Predicate.Equal(source) || rebuilt.Plan.Arguments[0] != "run" || rebuilt.Protocol != nil {
						t.Fatalf("the predecessor no longer reconstructs its run contract: predicate=%+v argv=%q", rebuilt.Plan.Predicate, rebuilt.Plan.Arguments)
					}
				})
			}
		}
	}
}

// requireACPSuccessor requires the successor of a run record to be a fresh ACP
// admission whose environment and writable roots come from current, never
// from the predecessor record, and whose protocol resumes exactly the
// recorded session.
func requireACPSuccessor(t *testing.T, request taskspec.TaskRecord, predecessor taskmeta.MetaRecord, current []string) {
	t.Helper()
	candidate, err := PrepareSuccessorCandidate(request, predecessor, current)
	if err != nil {
		t.Fatal(err)
	}
	successor := requireStaticAdmission(t, candidate)
	if !slices.Equal(successor.Plan.Arguments, []string{"acp"}) || !successor.Plan.Predicate.Equal(acpprotocol.ReferenceForMode(request.Mode)) ||
		successor.Effective.Policy.ProfileRevision != oclaunch.ACPProfileRevision || successor.Identity != nil || successor.Protocol == nil {
		t.Fatalf("successor is not an ACP admission: argv=%q predicate=%+v revision=%q", successor.Plan.Arguments, successor.Plan.Predicate, successor.Effective.Policy.ProfileRevision)
	}
	requireCurrentLaunchEnvironment(t, request, predecessor, successor, current)
	protocol, err := successor.Protocol(tasksession.SessionExpectation{Required: true, ID: ocfixture.Session}, func(tasksession.SessionIdentity) error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	if _, err = protocol.Start([]byte("follow-up brief")); err != nil {
		t.Fatal(err)
	}
	update, err := protocol.Receive([]byte(ocfixture.InitializeResult(1, true)))
	if err != nil || len(update.Outbound) != 1 || !bytes.Contains(update.Outbound[0], []byte(`"method":"session/resume","params":{"sessionId":"`+ocfixture.Session+`"`)) {
		t.Fatalf("successor does not resume the exact recorded session: frames=%d err=%v", len(update.Outbound), err)
	}
	if _, err = successor.Protocol(tasksession.SessionExpectation{}, func(tasksession.SessionIdentity) error { return nil }); err == nil {
		t.Fatal("successor protocol accepted a fresh-session expectation")
	}
}

// requireCurrentLaunchEnvironment requires successor to launch with the
// environment and writable roots a fresh admission under current selects, and
// with no entry that only the predecessor record carried.
func requireCurrentLaunchEnvironment(t *testing.T, request taskspec.TaskRecord, predecessor taskmeta.MetaRecord, successor providerprofile.PreparedProfile, current []string) {
	t.Helper()
	fresh, err := PrepareCandidate(request, current)
	if err != nil {
		t.Fatal(err)
	}
	want := requireStaticAdmission(t, fresh)
	if !slices.Equal(successor.Plan.Environment, want.Plan.Environment) || !slices.Equal(successor.WritableRoots, want.WritableRoots) {
		t.Fatalf("successor environment (%s) or writable roots differ from the current environment's (%s)", summarizeValues(successor.Plan.Environment), summarizeValues(want.Plan.Environment))
	}
	for _, entry := range predecessor.Environment {
		if !slices.Contains(want.Plan.Environment, entry) && slices.Contains(successor.Plan.Environment, entry) {
			t.Fatal("successor kept a launch entry that only the predecessor record carried")
		}
	}
}

func TestSuccessorOfRunPredecessorNeverOpensANewSession(t *testing.T) {
	fixture := newSuccessorFixture(t, oclaunch.ModeReadOnly, oclaunch.NativeV1)
	request := fixture.request
	request.PriorSession = nil
	if _, err := PrepareSuccessorCandidate(request, fixture.run, os.Environ()); !errors.Is(err, nativemode.ErrUnsupportedProfile) {
		t.Fatalf("successor without the recorded session error=%v", err)
	}
}

func TestSuccessorCandidateDoesNotModifyThePredecessorRecord(t *testing.T) {
	for _, dialect := range []oclaunch.Dialect{oclaunch.NativeV1, oclaunch.NativeV2} {
		fixture := newSuccessorFixture(t, oclaunch.ModeWorkspaceWrite, dialect)
		before := snapshotMeta(fixture.run)
		if _, err := PrepareSuccessorCandidate(fixture.request, fixture.run, os.Environ()); err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(before, fixture.run) {
			t.Errorf("dialect %d: predecessor record changed", dialect)
		}
	}
}

// TestSuccessorCandidateLeavesEveryOtherRecordAsReconstructed pairs each ACP
// and unknown record with the reconstruction of the same record under the same
// caller environment: the successor must behave identically, error included.
// A pure-mode record is covered by TestSuccessorOfPureRecordUsesCurrentEnvironment.
func TestSuccessorCandidateLeavesEveryOtherRecordAsReconstructed(t *testing.T) {
	for _, mode := range []string{oclaunch.ModeReadOnly, oclaunch.ModeWorkspaceWrite} {
		fixture := newSuccessorFixture(t, mode, oclaunch.NativeV2)
		altered := acpprotocol.ReferenceForMode(mode)
		altered.SHA256 = strings.Repeat("1", 64)
		cases := map[string]taskmeta.MetaRecord{
			"acp":                      fixture.acp,
			"acp altered predicate":    withPredicate(fixture.acp, altered),
			"acp run predicate":        withPredicate(fixture.acp, runcontract.ReferenceForMode(mode)),
			"acp other mode predicate": withPredicate(fixture.acp, acpprotocol.ReferenceForMode(otherMode(mode))),
			"unknown revision":         withRevision(fixture.run, "opencode-future-v9"),
		}
		for name, meta := range cases {
			t.Run(mode+"/"+name, func(t *testing.T) {
				requireSameCandidateOutcome(t, fixture.request, meta)
			})
		}
	}
}

func withPredicate(meta taskmeta.MetaRecord, reference predicateref.PredicateRef) taskmeta.MetaRecord {
	meta.Predicate = reference
	return meta
}

func withRevision(meta taskmeta.MetaRecord, revision string) taskmeta.MetaRecord {
	policy := *meta.EffectiveConfig.Policy
	policy.ProfileRevision = revision
	meta.EffectiveConfig.Policy = &policy
	return meta
}

func otherMode(mode string) string {
	if mode == oclaunch.ModeReadOnly {
		return oclaunch.ModeWorkspaceWrite
	}
	return oclaunch.ModeReadOnly
}

func requireSameCandidateOutcome(t *testing.T, request taskspec.TaskRecord, meta taskmeta.MetaRecord) {
	t.Helper()
	reconstructed, existingErr := PrepareExistingCandidate(request, meta, os.Environ())
	successor, successorErr := PrepareSuccessorCandidate(request, meta, os.Environ())
	if (existingErr == nil) != (successorErr == nil) || (existingErr != nil && existingErr.Error() != successorErr.Error()) {
		t.Fatalf("successor error=%v, reconstruction error=%v", successorErr, existingErr)
	}
	if existingErr != nil {
		return
	}
	if !slices.Equal(reconstructed.WritableRoots, successor.WritableRoots) || (reconstructed.Admit == nil) != (successor.Admit == nil) {
		t.Fatal("successor candidate differs from the reconstructed candidate")
	}
	if reconstructed.Admit != nil {
		want, wantErr := reconstructed.Admit()
		got, gotErr := successor.Admit()
		if wantErr != nil || gotErr != nil || !got.Plan.Predicate.Equal(want.Plan.Predicate) {
			t.Fatalf("successor admission predicate %+v err=%v, reconstructed %+v err=%v", got.Plan.Predicate, gotErr, want.Plan.Predicate, wantErr)
		}
		return
	}
	facts, err := providerfacts.EncodeInspectionFacts(providerfacts.RuntimeFacts{
		Executable: reconstructed.Inspection.Executable, SHA256: reconstructed.Inspection.ExecutableSHA256,
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	want, wantErr := reconstructed.Finalize(facts, time.Now())
	got, gotErr := successor.Finalize(facts, time.Now())
	if (wantErr == nil) != (gotErr == nil) || !got.Plan.Predicate.Equal(want.Plan.Predicate) {
		t.Fatalf("successor finalized %+v err=%v, reconstruction %+v err=%v", got.Plan.Predicate, gotErr, want.Plan.Predicate, wantErr)
	}
}

// TestACPV1RecordReconstructsV1AndItsSuccessorUsesV2 keeps an admitted
// acp-v1 record on acp-v1 for reconstruction, while its new exact-session
// successor resumes the recorded session under the current acp-v2 contract.
// The predecessor record never changes.
func TestACPV1RecordReconstructsV1AndItsSuccessorUsesV2(t *testing.T) {
	for _, mode := range []string{oclaunch.ModeReadOnly, oclaunch.ModeWorkspaceWrite} {
		t.Run(mode, func(t *testing.T) {
			fixture := newSuccessorFixture(t, mode, oclaunch.NativeV2)
			for _, recorded := range []predicateref.PredicateRef{acpprotocol.V1ReferenceForMode(mode), acpprotocol.ReferenceForMode(mode)} {
				predecessor := withPredicate(fixture.acp, recorded)
				predecessor.Environment = slices.Clone(fixture.acp.Environment)
				before := snapshotMeta(predecessor)
				requireACPSuccessor(t, fixture.request, predecessor, os.Environ())
				reconstructed, err := PrepareExistingCandidate(fixture.request, predecessor, os.Environ())
				if err != nil {
					t.Fatal(err)
				}
				if rebuilt := requireStaticAdmission(t, reconstructed); !rebuilt.Plan.Predicate.Equal(recorded) || !slices.Equal(rebuilt.Plan.Arguments, []string{"acp"}) {
					t.Fatalf("%s record reconstructed predicate=%+v argv=%q", recorded.Version, rebuilt.Plan.Predicate, rebuilt.Plan.Arguments)
				}
				if !reflect.DeepEqual(before, predecessor) {
					t.Fatalf("%s predecessor record changed", recorded.Version)
				}
			}
		})
	}
}

// A follow-up's own request picks its contract, whichever way the predecessor
// ran, and both resume the exact recorded session.
func TestSuccessorFollowsItsOwnInteractiveRequest(t *testing.T) {
	for _, mode := range []string{oclaunch.ModeReadOnly, oclaunch.ModeWorkspaceWrite} {
		fixture := newSuccessorFixture(t, mode, oclaunch.NativeV2)
		interactive := fixture.request
		interactive.RequestedConfig.Interactive = true
		for name, predecessor := range map[string]taskmeta.MetaRecord{
			"ordinary":    fixture.acp,
			"interactive": withPredicate(fixture.acp, acpprotocol.InteractiveReferenceForMode(mode)),
			"native run":  fixture.run,
		} {
			t.Run(mode+"/"+name, func(t *testing.T) {
				requireACPSuccessor(t, fixture.request, predecessor, os.Environ())
				candidate, err := PrepareSuccessorCandidate(interactive, predecessor, os.Environ())
				if err != nil {
					t.Fatal(err)
				}
				requireInteractiveResume(t, requireStaticAdmission(t, candidate), mode)
			})
		}
		// An admitted record keeps the contract it was admitted with.
		recorded := withPredicate(fixture.acp, acpprotocol.InteractiveReferenceForMode(mode))
		candidate, err := PrepareExistingCandidate(interactive, recorded, os.Environ())
		if err != nil {
			t.Fatal(err)
		}
		requireInteractiveResume(t, requireStaticAdmission(t, candidate), mode)
		for name, refused := range map[string]func() error{
			"interactive record read as ordinary": func() error {
				_, err := PrepareExistingCandidate(fixture.request, recorded, os.Environ())
				return err
			},
			"ordinary record read as interactive": func() error { _, err := PrepareExistingCandidate(interactive, fixture.acp, os.Environ()); return err },
			"run record read as interactive":      func() error { _, err := PrepareExistingCandidate(interactive, fixture.run, os.Environ()); return err },
		} {
			if err := refused(); !errors.Is(err, nativemode.ErrUnsupportedProfile) {
				t.Errorf("%s/%s: %v", mode, name, err)
			}
		}
	}
}

func TestPureRecordCannotContinueAsAnInteractiveTask(t *testing.T) {
	scenario := newSuccessorScenario(t, oclaunch.ModeReadOnly)
	scenario.request.RequestedConfig.Interactive = true
	if _, err := PrepareSuccessorCandidate(scenario.request, scenario.pure, scenario.scope); !errors.Is(err, nativemode.ErrUnsupportedProfile) {
		t.Fatalf("interactive successor of a pure record: %v", err)
	}
}

func requireInteractiveResume(t *testing.T, admitted providerprofile.PreparedProfile, mode string) {
	t.Helper()
	if !slices.Equal(admitted.Plan.Arguments, []string{"acp"}) || !admitted.Plan.Predicate.Equal(acpprotocol.InteractiveReferenceForMode(mode)) || admitted.Protocol != nil || admitted.Identity != nil || admitted.Interaction == nil {
		t.Fatalf("not an interactive ACP admission: argv=%q predicate=%+v", admitted.Plan.Arguments, admitted.Plan.Predicate)
	}
	protocol, err := admitted.Interaction(tasksession.SessionExpectation{Required: true, ID: ocfixture.Session}, func(tasksession.SessionIdentity) error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	if _, err = protocol.Start([]byte("follow-up brief")); err != nil {
		t.Fatal(err)
	}
	update, err := protocol.Receive([]byte(ocfixture.InitializeResult(1, true)))
	if err != nil || len(update.Outbound) != 1 || !bytes.Contains(update.Outbound[0], []byte(`"method":"session/resume","params":{"sessionId":"`+ocfixture.Session+`"`)) {
		t.Fatalf("the exact recorded session is not resumed: frames=%d err=%v", len(update.Outbound), err)
	}
}

// namedPredecessor is an admitted predecessor record under one dialect.
type namedPredecessor struct {
	name string
	meta taskmeta.MetaRecord
}

// successorScenario separates two launch environments. The predecessors were
// admitted under the saved one (A). The successor's caller selects the
// provided one (B), whose PATH holds a different opencode executable. The
// process environment is a third, unrelated one.
type successorScenario struct {
	request     taskspec.TaskRecord
	saved       launchHome
	provided    launchHome
	scope       []string
	providedCLI string
	// native lists the predecessors whose successor continues through ACP.
	native []namedPredecessor
	// pure is the historical adapter-owned pure-mode record.
	pure taskmeta.MetaRecord
}

func newSuccessorScenario(t *testing.T, mode string) successorScenario {
	t.Helper()
	request := recordedEnvironmentFixture(t, mode)
	// The pure-mode workspace-write policy requires the workspace to be a Git
	// worktree root.
	if err := os.Mkdir(filepath.Join(request.CanonicalCwd, ".git"), 0o700); err != nil {
		t.Fatal(err)
	}
	request.PriorSession = &taskspec.PriorSession{Provider: oclaunch.Provider, ConversationID: ocfixture.Session, PredecessorTaskID: successorPredecessorTask}
	saved, provided := newLaunchHome(t, "saved"), newLaunchHome(t, "provided")
	saved.apply(t)
	current, err := PrepareCandidate(request, os.Environ())
	if err != nil {
		t.Fatal(err)
	}
	admitted := requireStaticAdmission(t, current)
	acp := taskmeta.MetaRecord{
		EffectiveConfig: admitted.Effective, RuntimePreflightSHA256: admitted.RuntimePreflightSHA256,
		Environment: slices.Clone(admitted.Plan.Environment), EnvironmentRecorded: true, Predicate: admitted.Plan.Predicate,
	}
	runV1, _ := historicalRunRecord(t, request, oclaunch.NativeV1)
	runV2, _ := historicalRunRecord(t, request, oclaunch.NativeV2)
	newLaunchHome(t, "ambient").apply(t)
	scope, providedCLI := provided.selectedEnvironment(t)
	return successorScenario{
		request: request, saved: saved, provided: provided, scope: scope, providedCLI: providedCLI,
		native: []namedPredecessor{
			{"native v1 run", runV1},
			{"native v2 run", runV2},
			{"acp v1", withPredicate(acp, acpprotocol.V1ReferenceForMode(mode))},
			{"acp v2", acp},
		},
		pure: withRevision(withPredicate(runV2, runcontract.LegacyReferenceForMode(mode)), oclaunch.ProfileRevision),
	}
}

// snapshotMeta returns a deep copy of the parts of meta a successor could
// mutate, so reflect.DeepEqual detects any change to the original.
func snapshotMeta(meta taskmeta.MetaRecord) taskmeta.MetaRecord {
	meta.Environment = slices.Clone(meta.Environment)
	if meta.EffectiveConfig.Policy != nil {
		policy := *meta.EffectiveConfig.Policy
		policy.WritableRoots = slices.Clone(policy.WritableRoots)
		policy.Sources = slices.Clone(policy.Sources)
		meta.EffectiveConfig.Policy = &policy
	}
	return meta
}

func inspectionDigest(t *testing.T, candidate providercandidate.ProfileCandidate) string {
	t.Helper()
	_, digest, err := candidate.Inspection.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	return digest
}

// requireFreshACPSuccessor requires the successor of meta under scope to be
// exactly the fresh ACP admission that scope selects, with the executable
// found through scope.
func requireFreshACPSuccessor(t *testing.T, request taskspec.TaskRecord, meta taskmeta.MetaRecord, scope []string) providercandidate.ProfileCandidate {
	t.Helper()
	fresh, err := PrepareCandidate(request, scope)
	if err != nil {
		t.Fatal(err)
	}
	candidate, err := PrepareSuccessorCandidate(request, meta, scope)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := inspectionDigest(t, candidate), inspectionDigest(t, fresh); got != want {
		t.Fatalf("successor inspection definition %s differs from the one the current environment selects %s", got, want)
	}
	if candidate.Inspection.Executable != fresh.Inspection.Executable || candidate.Inspection.ExecutableSHA256 != fresh.Inspection.ExecutableSHA256 {
		t.Fatal("successor executable was not resolved through the current environment")
	}
	if !slices.Equal(candidate.WritableRoots, fresh.WritableRoots) {
		t.Fatalf("successor writable roots (%s) differ from the current environment's (%s)", summarizeValues(candidate.WritableRoots), summarizeValues(fresh.WritableRoots))
	}
	successor, want := requireStaticAdmission(t, candidate), requireStaticAdmission(t, fresh)
	if !slices.Equal(successor.Plan.Environment, want.Plan.Environment) || !slices.Equal(successor.Effective.Policy.WritableRoots, want.Effective.Policy.WritableRoots) ||
		successor.Effective.Policy.RuntimeSHA256 != want.Effective.Policy.RuntimeSHA256 || successor.RuntimePreflightSHA256 != want.RuntimePreflightSHA256 {
		t.Fatal("successor launch environment, recorded roots or capability proof differ from the current environment's")
	}
	return candidate
}

func TestSuccessorUsesCurrentEnvironmentAndLeavesPredecessorUntouched(t *testing.T) {
	for _, mode := range []string{oclaunch.ModeReadOnly, oclaunch.ModeWorkspaceWrite} {
		scenario := newSuccessorScenario(t, mode)
		for _, predecessor := range scenario.native {
			t.Run(mode+"/"+predecessor.name, func(t *testing.T) {
				before := snapshotMeta(predecessor.meta)
				candidate := requireFreshACPSuccessor(t, scenario.request, predecessor.meta, scenario.scope)
				requireSelectors(t, "successor inspection environment", candidate.Inspection.Environment, scenario.provided.selectors())
				requireNoPath(t, "successor inspection environment", candidate.Inspection.Environment, scenario.saved.paths())
				requireNoPath(t, "successor writable roots", candidate.WritableRoots, scenario.saved.paths())
				if candidate.Inspection.Executable != scenario.providedCLI {
					t.Fatalf("successor executable %q want the current PATH's %q", candidate.Inspection.Executable, scenario.providedCLI)
				}
				if !reflect.DeepEqual(before, predecessor.meta) {
					t.Fatal("successor preparation modified the predecessor record")
				}
			})
		}
	}
}

// An admitted record is still reconstructed from its own saved environment and
// roots after a successor was prepared from it under another environment.
func TestAdmittedRecordStillReconstructsFromItsOwnEnvironment(t *testing.T) {
	scenario := newSuccessorScenario(t, oclaunch.ModeWorkspaceWrite)
	for _, predecessor := range scenario.native {
		t.Run(predecessor.name, func(t *testing.T) {
			if _, err := PrepareSuccessorCandidate(scenario.request, predecessor.meta, scenario.scope); err != nil {
				t.Fatal(err)
			}
			existing, err := PrepareExistingCandidate(scenario.request, predecessor.meta, scenario.scope)
			if err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(existing.Inspection.Environment, predecessor.meta.Environment) ||
				!slices.Equal(existing.WritableRoots, predecessor.meta.EffectiveConfig.Policy.WritableRoots) {
				t.Fatal("reconstruction no longer uses the record's saved environment and writable roots")
			}
			requireSelectors(t, "reconstructed launch environment", existing.Inspection.Environment, scenario.saved.selectors())
			requireNoPath(t, "reconstructed launch environment", existing.Inspection.Environment, scenario.provided.paths())
			if existing.Inspection.Executable != scenario.providedCLI {
				t.Fatalf("reconstruction executable %q want the caller scope's %q", existing.Inspection.Executable, scenario.providedCLI)
			}
		})
	}
}

// The default selectors derive their roots from HOME alone. Explicit
// selectors name further roots. Both come from the current environment.
func TestSuccessorDerivesRootsFromDefaultAndExplicitSelectors(t *testing.T) {
	scenario := newSuccessorScenario(t, oclaunch.ModeReadOnly)
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	configDir, stateHome := filepath.Join(root, "config-dir"), filepath.Join(root, "state")
	for _, path := range []string{configDir, stateHome} {
		if err = os.MkdirAll(path, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	path := slices.IndexFunc(scenario.scope, func(entry string) bool { return len(entry) > 5 && entry[:5] == "PATH=" })
	defaults := []string{"HOME=" + scenario.provided.home, scenario.scope[path]}
	explicit := append(slices.Clone(scenario.provided.selectors()), scenario.scope[path], "OPENCODE_CONFIG_DIR="+configDir, "XDG_STATE_HOME="+stateHome)
	for name, environment := range map[string][]string{"default": defaults, "explicit": explicit} {
		for _, predecessor := range scenario.native {
			t.Run(name+"/"+predecessor.name, func(t *testing.T) {
				candidate := requireFreshACPSuccessor(t, scenario.request, predecessor.meta, environment)
				if explicitRoots := slices.Contains(candidate.WritableRoots, configDir) && slices.Contains(candidate.WritableRoots, filepath.Join(stateHome, "opencode")); explicitRoots != (name == "explicit") {
					t.Fatalf("explicit selector roots present=%v in the %s environment", explicitRoots, name)
				}
				requireNoPath(t, "successor writable roots", candidate.WritableRoots, scenario.saved.paths())
			})
		}
	}
}

// A new successor whose caller environment is unusable fails; it never falls
// back to the predecessor's valid saved environment.
func TestSuccessorRefusesInvalidCurrentEnvironment(t *testing.T) {
	scenario := newSuccessorScenario(t, oclaunch.ModeReadOnly)
	withoutKey := func(prefix string) []string {
		return slices.DeleteFunc(slices.Clone(scenario.scope), func(entry string) bool { return len(entry) >= len(prefix) && entry[:len(prefix)] == prefix })
	}
	invalid := map[string][]string{
		"empty":         {},
		"no HOME":       withoutKey("HOME="),
		"no PATH":       withoutKey("PATH="),
		"malformed":     append(slices.Clone(scenario.scope), "NOT_AN_ASSIGNMENT"),
		"duplicate key": append(slices.Clone(scenario.scope), "TZ=UTC", "TZ=UTC"),
		"NUL value":     append(slices.Clone(scenario.scope), "TZ=U\x00TC"),
	}
	predecessors := append(slices.Clone(scenario.native), namedPredecessor{"pure", scenario.pure})
	for name, environment := range invalid {
		for _, predecessor := range predecessors {
			t.Run(name+"/"+predecessor.name, func(t *testing.T) {
				if _, err := PrepareSuccessorCandidate(scenario.request, predecessor.meta, environment); !errors.Is(err, nativemode.ErrUnsupportedProfile) {
					t.Fatalf("successor with an invalid current environment error=%v want nativemode.ErrUnsupportedProfile", err)
				}
			})
		}
	}
}

// A predecessor with no recorded environment or an empty recorded one does not
// change the successor, which reads the current environment either way. The
// empty record still fails closed for its own reconstruction.
func TestSuccessorIgnoresUnrecordedAndEmptyRecordedEnvironment(t *testing.T) {
	scenario := newSuccessorScenario(t, oclaunch.ModeReadOnly)
	for _, predecessor := range scenario.native {
		unrecorded := predecessor.meta
		unrecorded.Environment, unrecorded.EnvironmentRecorded = nil, false
		empty := predecessor.meta
		empty.Environment, empty.EnvironmentRecorded = []string{}, true
		for name, meta := range map[string]taskmeta.MetaRecord{"unrecorded": unrecorded, "recorded empty": empty} {
			t.Run(predecessor.name+"/"+name, func(t *testing.T) {
				requireFreshACPSuccessor(t, scenario.request, meta, scenario.scope)
			})
		}
		if _, err := PrepareExistingCandidate(scenario.request, empty, scenario.scope); !errors.Is(err, nativemode.ErrUnsupportedProfile) {
			t.Fatalf("%s: reconstruction of a recorded empty environment error=%v want nativemode.ErrUnsupportedProfile", predecessor.name, err)
		}
	}
}

// The pure-mode dialect is kept, with its recorded predicate. Its launch
// environment and writable roots are the ones the current environment selects
// under that dialect, not the record's.
func TestSuccessorOfPureRecordUsesCurrentEnvironment(t *testing.T) {
	for _, mode := range []string{oclaunch.ModeReadOnly, oclaunch.ModeWorkspaceWrite} {
		t.Run(mode, func(t *testing.T) {
			scenario := newSuccessorScenario(t, mode)
			before := snapshotMeta(scenario.pure)
			want, err := PrepareExistingCandidate(scenario.request, taskmeta.MetaRecord{Predicate: scenario.pure.Predicate}, scenario.scope)
			if err != nil {
				t.Fatal(err)
			}
			candidate, err := PrepareSuccessorCandidate(scenario.request, scenario.pure, scenario.scope)
			if err != nil {
				t.Fatal(err)
			}
			if got, wantDigest := inspectionDigest(t, candidate), inspectionDigest(t, want); got != wantDigest {
				t.Fatalf("pure successor inspection definition %s want the current environment's %s", got, wantDigest)
			}
			if !slices.Equal(candidate.WritableRoots, want.WritableRoots) {
				t.Fatal("pure successor writable roots are not the current environment's")
			}
			requireNoPath(t, "pure successor inspection environment", candidate.Inspection.Environment, scenario.saved.paths())
			requireNoPath(t, "pure successor writable roots", candidate.WritableRoots, scenario.saved.paths())
			if candidate.Admit != nil || candidate.Inspection.Executable != scenario.providedCLI || len(candidate.Inspection.Arguments) == 0 {
				t.Fatal("pure successor is not the pure-mode policy inspection under the current scope")
			}
			if !reflect.DeepEqual(before, scenario.pure) {
				t.Fatal("pure successor preparation modified the predecessor record")
			}
		})
	}
}

// Unknown revisions and unknown ACP predicates stay refused whatever the
// current environment, and the refusal precedes any use of it.
func TestSuccessorRefusesUnknownRecordsUnderCurrentEnvironment(t *testing.T) {
	scenario := newSuccessorScenario(t, oclaunch.ModeReadOnly)
	altered := acpprotocol.ReferenceForMode(oclaunch.ModeReadOnly)
	altered.SHA256 = "1111111111111111111111111111111111111111111111111111111111111111"
	acp := scenario.native[3].meta
	for name, meta := range map[string]taskmeta.MetaRecord{
		"unknown revision":      withRevision(scenario.native[1].meta, "opencode-future-v9"),
		"acp altered predicate": withPredicate(acp, altered),
	} {
		t.Run(name, func(t *testing.T) {
			_, existingErr := PrepareExistingCandidate(scenario.request, meta, scenario.scope)
			_, successorErr := PrepareSuccessorCandidate(scenario.request, meta, scenario.scope)
			if !errors.Is(successorErr, nativemode.ErrUnsupportedProfile) || existingErr == nil || existingErr.Error() != successorErr.Error() {
				t.Fatalf("successor error=%v, reconstruction error=%v", successorErr, existingErr)
			}
		})
	}
}

// Rebuilding a successor from the filtered inspection environment of one built
// from the raw caller environment gives the same inspection definition, as the
// inspection worker does when it re-derives the candidate.
func TestSuccessorInspectionEnvironmentRoundTrips(t *testing.T) {
	for _, mode := range []string{oclaunch.ModeReadOnly, oclaunch.ModeWorkspaceWrite} {
		scenario := newSuccessorScenario(t, mode)
		raw := append(slices.Clone(scenario.scope), "OPENAI_API_KEY=not-retained", "OPENCODE_CONFIG_CONTENT={}", "UNRELATED_SETTING=1",
			"OPENCODE_CONFIG_DIR="+scenario.provided.configHome)
		predecessors := append(slices.Clone(scenario.native), namedPredecessor{"pure", scenario.pure})
		for _, predecessor := range predecessors {
			t.Run(mode+"/"+predecessor.name, func(t *testing.T) {
				requireInspectionRoundTrip(t, scenario.request, predecessor.meta, raw)
			})
		}
	}
}

func requireInspectionRoundTrip(t *testing.T, request taskspec.TaskRecord, predecessor taskmeta.MetaRecord, raw []string) {
	t.Helper()
	first, err := PrepareSuccessorCandidate(request, predecessor, raw)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range []string{"OPENAI_API_KEY=not-retained", "UNRELATED_SETTING=1"} {
		if slices.Contains(first.Inspection.Environment, entry) {
			t.Fatal("inspection environment retained an unfiltered caller variable")
		}
	}
	rebuilt, err := PrepareSuccessorCandidate(request, predecessor, first.Inspection.Environment)
	if err != nil {
		t.Fatalf("successor from its own filtered inspection environment: %v", err)
	}
	if got, want := inspectionDigest(t, rebuilt), inspectionDigest(t, first); got != want {
		t.Fatalf("rebuilt inspection definition %s differs from the original %s", got, want)
	}
	if !slices.Equal(rebuilt.WritableRoots, first.WritableRoots) {
		t.Fatal("rebuilt writable roots differ from the original")
	}
}
