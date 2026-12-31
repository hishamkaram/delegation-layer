package app

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	admissionrequest "github.com/hishamkaram/delegation-layer/internal/admission/request"
	"github.com/hishamkaram/delegation-layer/internal/app/nativecatalog"
	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	"github.com/hishamkaram/delegation-layer/internal/app/sessionexpectation"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/acppredicate"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/acpstream"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/earlyclose"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/fixtureturn"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/providerinstall"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/recheckrecords"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/recordedrun"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/selectorproof"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/successorproof"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/taskimage"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/upgradeevidence"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/upgradepreparation"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/upgradetarget"
	"github.com/hishamkaram/delegation-layer/internal/config"
	exectransport "github.com/hishamkaram/delegation-layer/internal/execution/transport"
	providercandidate "github.com/hishamkaram/delegation-layer/internal/provider/candidate"
	acpprotocol "github.com/hishamkaram/delegation-layer/internal/provider/opencode/acp"
	supervisorfixturepaths "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/paths"
	"github.com/hishamkaram/delegation-layer/internal/task"
	outputdiagnostic "github.com/hishamkaram/delegation-layer/internal/task/diagnostic"
	effectivepolicy "github.com/hishamkaram/delegation-layer/internal/task/effective"
	"github.com/hishamkaram/delegation-layer/internal/task/exitrecord"
	"github.com/hishamkaram/delegation-layer/internal/task/metarecord"
	taskoutcome "github.com/hishamkaram/delegation-layer/internal/task/outcome"
	"github.com/hishamkaram/delegation-layer/internal/task/predicateref"
	"github.com/hishamkaram/delegation-layer/internal/task/providerref"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	taskrequest "github.com/hishamkaram/delegation-layer/internal/task/request"
	tasksession "github.com/hishamkaram/delegation-layer/internal/task/session"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	tasktaskmeta "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/taskmeta"
)

// These consumer tests compose the production catalog, store, admission and
// collection with deterministic ACP and run evidence. They launch no provider:
// native OpenCode behavior is proven only by Root's native acceptance runs.

func TestOpenCodeFreshAdmissionUsesOnlyTheACPMachineProtocol(t *testing.T) {
	for _, mode := range []string{config.ModeReadOnly, config.ModeWorkspaceWrite} {
		t.Run(mode, func(t *testing.T) {
			requireOpenCodeFreshAdmission(t, mode)
		})
	}
}

// requireOpenCodeFreshAdmission admits a fresh task through the production
// catalog: static `acp --help` inspection, ACP argv and predicate, one machine
// protocol factory, and the user channel alone for an interactive request.
func requireOpenCodeFreshAdmission(t *testing.T, mode string) {
	t.Helper()
	environment := providerinstall.Inert(t, "opencode")
	workspace := supervisorfixturepaths.CanonicalTempDir(t)
	catalog := nativecatalog.New()
	request, err := admissionrequest.BuildRequest(strings.Repeat("a", 32), strings.Repeat("b", 32), upgradetarget.OpenCode, workspace, taskrequest.TaskConfig{Permission: mode, Budget: "1m0s"}, []byte("brief"), nil)
	if err != nil {
		t.Fatal(err)
	}
	candidate, err := catalog.Candidate(request, environment)
	if err != nil {
		t.Fatal(err)
	}
	if runtime := candidate.Inspection.Runtime; !slices.Equal(runtime.HelpArgs, []string{"acp"}) || len(runtime.RequiredFlags) != 0 {
		t.Fatalf("static runtime inspection help=%q flags=%q, want help [acp] and no invented flag", runtime.HelpArgs, runtime.RequiredFlags)
	}
	profile, err := candidate.Admit()
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(profile.Plan.Arguments, []string{"acp"}) || !profile.Plan.Predicate.Equal(acppredicate.Current(t, mode)) || profile.Identity != nil || profile.Interaction != nil {
		t.Fatalf("fresh profile argv=%q predicate=%+v identity=%t interaction=%t", profile.Plan.Arguments, profile.Plan.Predicate, profile.Identity != nil, profile.Interaction != nil)
	}
	assertOpenCodeFreshProtocol(t, profile)
	interactive := request
	interactive.RequestedConfig.Interactive = true
	candidate, err = catalog.Candidate(interactive, environment)
	if err != nil {
		t.Fatal(err)
	}
	assertOpenCodeInteractiveAdmission(t, candidate, mode)
}

func assertOpenCodeInteractiveAdmission(t *testing.T, candidate providercandidate.ProfileCandidate, mode string) {
	t.Helper()
	profile, err := candidate.Admit()
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(profile.Plan.Arguments, []string{"acp"}) || !profile.Plan.Predicate.Equal(acpprotocol.InteractiveReferenceForMode(mode)) || profile.Identity != nil || profile.Protocol != nil || profile.Interaction == nil {
		t.Fatalf("interactive profile argv=%q predicate=%+v", profile.Plan.Arguments, profile.Plan.Predicate)
	}
}

// assertOpenCodeFreshProtocol opens the profile's one machine protocol with a
// fresh expectation; it starts with initialize and records no identity yet.
func assertOpenCodeFreshProtocol(t *testing.T, profile PreparedProfile) {
	t.Helper()
	calls := 0
	protocol, interaction, err := profile.OpenProtocol(tasksession.SessionExpectation{}, func(tasksession.SessionIdentity) error { calls++; return nil })
	if err != nil || protocol == nil || interaction != nil {
		t.Fatalf("OpenProtocol protocol=%t interaction=%t err=%v", protocol != nil, interaction != nil, err)
	}
	frames, err := protocol.Start([]byte("brief"))
	if err != nil || len(frames) != 1 || !bytes.Contains(frames[0], []byte(`"method":"initialize"`)) || calls != 0 {
		t.Fatalf("Start frames=%d err=%v identity calls=%d", len(frames), err, calls)
	}
}

func closeOpenCodeStore(t *testing.T, store *taskdir.Store) {
	t.Helper()
	if err := store.Close(); err != nil {
		t.Error(err)
	}
}

func closeOpenCodeTask(t *testing.T, td *taskdir.TaskDir) {
	t.Helper()
	if err := td.Close(); err != nil {
		t.Error(err)
	}
}

// The public continuation of a historical OpenCode run task is a migration,
// not an output-only upgrade: the successor is a new ACP admission that
// resumes the exact recorded session with the recorded environment and
// writable roots. Run argv, the run effective configuration and the run
// capability digest remain historical assertions, not migration requirements.

// openCodeOtherSession is a well-formed session the predecessor never recorded.
const openCodeOtherSession = "ses_01J9K7P2E5S8V1Z3B2C4D6F8G1"

// TestOpenCodeRunPredecessorContinuesThroughACP creates exact-session
// successors of sealed run predecessors under v2, v3, v4 and v5, in both modes,
// through both public entry points. The seed matrix records the
// opencode-native-v2 dialect; the released native-permissions-v1 dialect is
// additional coverage of the same migration.
func TestOpenCodeRunPredecessorContinuesThroughACP(t *testing.T) {
	for _, revision := range recordedrun.Revisions() {
		for _, testCase := range upgradetarget.OpenCodeMigrations(t, revision) {
			for _, entry := range outputUpgradeEntryPoints() {
				t.Run(revision+"/"+testCase.Mode+"/v"+testCase.Source.Version+"/"+entry.name, func(t *testing.T) {
					t.Parallel()
					runOpenCodeACPSuccessor(t, newOutputUpgradeFixture(t, testCase), entry)
				})
			}
		}
	}
}

func runOpenCodeACPSuccessor(t *testing.T, f *outputUpgradeFixture, entry outputUpgradeEntryPoint) {
	t.Helper()
	before := taskimage.Capture(t, f.root, upgradetarget.PredecessorID)
	result := entry.run(f)
	if result.code != 0 || result.err != nil || result.response.TaskRecord != "created" || result.response.TaskID == "" {
		t.Fatalf("%s did not create a successor: code=%d err=%v", entry.name, result.code, result.err)
	}
	assertOrdinarySubmissionCommandCount(t, f.commandLog, "add", 1)
	request, meta := readOutputUpgradeTask(t, f, result.response.TaskID)
	successorproof.Identity(t, f.testCase, f.session, request, meta)
	if !meta.Predicate.Equal(acppredicate.Current(t, f.testCase.Mode)) || meta.EffectiveConfig.Policy == nil || meta.EffectiveConfig.Policy.ProfileRevision != "opencode-acp-v1" {
		t.Fatalf("successor predicate=%+v, want the ACP contract", meta.Predicate)
	}
	if !slices.Equal(meta.Environment, f.meta.Environment) || !slices.Equal(meta.EffectiveConfig.Policy.WritableRoots, f.meta.EffectiveConfig.Policy.WritableRoots) || meta.ProviderExecutable != f.meta.ProviderExecutable {
		t.Fatalf("successor executable, environment (%s) or writable roots differ from the predecessor", selectorproof.Count(meta.Environment))
	}
	assertOpenCodeACPSuccessorLaunch(t, f, request, meta)
	assertOpenCodeACPSuccessorCollection(t, f, result.response.TaskID)
	if after := taskimage.Capture(t, f.root, upgradetarget.PredecessorID); !taskimage.Equal(before, after) {
		t.Error("predecessor bytes changed while creating its successor")
	}
	assertOpenCodeRunPredecessorRebuilds(t, f)
}

// assertOpenCodeRunPredecessorRebuilds requires the stored predecessor to keep
// its recorded run dialect and source predicate through reconstruction.
func assertOpenCodeRunPredecessorRebuilds(t *testing.T, f *outputUpgradeFixture) {
	t.Helper()
	request, meta := readOutputUpgradeTask(t, f, upgradetarget.PredecessorID)
	if meta.EffectiveConfig.Policy == nil || meta.EffectiveConfig.Policy.ProfileRevision != f.testCase.Revision {
		t.Fatalf("predecessor was not recorded under the %s run dialect", f.testCase.Revision)
	}
	rebuilt, err := prepareMatchedProfile(f.deps, f.root, request, meta)
	if err != nil || rebuilt.Plan.Arguments[0] != "run" || !rebuilt.Plan.Predicate.Equal(f.testCase.Source) || rebuilt.Effective.Policy.ProfileRevision != f.testCase.Revision {
		t.Fatalf("predecessor no longer rebuilds its run contract: err=%v", err)
	}
}

// assertOpenCodeACPSuccessorLaunch rebuilds the persisted successor through
// the production matcher. Its protocol refuses a fresh-session expectation,
// and a refused or mismatched resume fails without opening a new session.
func assertOpenCodeACPSuccessorLaunch(t *testing.T, f *outputUpgradeFixture, request taskspec.TaskRecord, meta metarecord.MetaRecord) {
	t.Helper()
	profile, err := prepareMatchedProfile(f.deps, f.root, request, meta)
	if err != nil {
		t.Fatalf("persisted successor does not rebuild: %v", err)
	}
	if !slices.Equal(profile.Plan.Arguments, []string{"acp"}) || !slices.Equal(profile.Plan.Environment, f.meta.Environment) || profile.Identity != nil {
		t.Fatalf("successor launch argv=%q identity observer=%t", profile.Plan.Arguments, profile.Identity != nil)
	}
	if _, _, err = profile.OpenProtocol(tasksession.SessionExpectation{}, func(tasksession.SessionIdentity) error { return nil }); err == nil {
		t.Fatal("successor protocol accepted a fresh-session expectation")
	}
	assertOpenCodeResumeFailures(t, profile, request)
}

// assertOpenCodeResumeFailures drives the successor protocol through each
// refused resume. None records an identity or sends session/new.
func assertOpenCodeResumeFailures(t *testing.T, profile PreparedProfile, request taskspec.TaskRecord) {
	t.Helper()
	noResume := `{"jsonrpc":"2.0","id":1,"result":{"protocolVersion":1,"agentCapabilities":{}}}`
	if update, recorded, err := openCodeSuccessorReceive(t, profile, request, noResume); err == nil || len(update.Outbound) != 0 || *recorded != 0 {
		t.Errorf("an agent without session/resume was accepted: frames=%d err=%v", len(update.Outbound), err)
	}
	for name, line := range map[string]string{
		"another session": `{"jsonrpc":"2.0","id":2,"result":{"sessionId":"` + openCodeOtherSession + `","configOptions":[]}}`,
		"refused resume":  `{"jsonrpc":"2.0","id":2,"error":{"code":-32002,"message":"session not found"}}`,
	} {
		update, recorded, err := openCodeSuccessorReceive(t, profile, request, acpstream.Initialize, line)
		opened := slices.ContainsFunc(update.Outbound, func(frame []byte) bool { return bytes.Contains(frame, []byte(`"session/new"`)) })
		switch {
		case opened || *recorded != 0:
			t.Errorf("%s: opened a new session=%t, identity records=%d", name, opened, *recorded)
		case name == "another session" && !errors.Is(err, taskfault.ErrIdentityMismatch):
			t.Errorf("%s: err=%v, want %v", name, err, taskfault.ErrIdentityMismatch)
		case name == "refused resume" && (err != nil || !update.Done || len(update.Outbound) != 0):
			t.Errorf("%s: err=%v done=%t frames=%d, want the turn ended", name, err, update.Done, len(update.Outbound))
		}
	}
}

// openCodeSuccessorReceive opens a new successor protocol with the canonical
// expectation, starts it, and feeds lines in order. It returns the last update
// and the first error, with the number of recorded identities.
func openCodeSuccessorReceive(t *testing.T, profile PreparedProfile, request taskspec.TaskRecord, lines ...string) (exectransport.InteractionUpdate, *int, error) {
	t.Helper()
	recorded := new(int)
	protocol, _, err := profile.OpenProtocol(sessionexpectation.FromRequest(&request), func(tasksession.SessionIdentity) error { *recorded++; return nil })
	if err != nil {
		t.Fatal(err)
	}
	if _, err = protocol.Start([]byte("follow-up brief")); err != nil {
		t.Fatal(err)
	}
	var update exectransport.InteractionUpdate
	for _, line := range lines {
		if update, err = protocol.Receive([]byte(line)); err != nil {
			return update, recorded, err
		}
	}
	return update, recorded, nil
}

// openCodeACPRun is what the persisted successor's own protocol did with one
// native stdout, observed through the task directory.
type openCodeACPRun struct {
	// methods are the outbound request methods in order.
	methods []string
	// resumed reports a session/resume naming exactly the recorded session.
	resumed bool
	// recorded counts the protocol's identity callbacks.
	recorded    int
	receiveErr  error
	completeErr error
	// identity is the persisted provider identity, nil when none was recorded.
	identity *providerref.ProviderRefRecord
	outcome  *taskoutcome.OutcomeRecord
	answer   string
}

// runOpenCodeACPSuccessorTask executes the persisted successor as the runner
// does, without a process: the rebuilt profile's own protocol is opened with
// the canonical expectation and the task directory's identity recorder, and
// its turn on the canonical seal path receives stdout line by line. The same
// stdout is then sealed under the persisted predicate and collected. Nothing
// else records the identity.
func runOpenCodeACPSuccessorTask(t *testing.T, f *outputUpgradeFixture, id, stdout string) openCodeACPRun {
	t.Helper()
	request, meta := readOutputUpgradeTask(t, f, id)
	profile, err := prepareMatchedProfile(f.deps, f.root, request, meta)
	if err != nil {
		t.Fatalf("persisted successor does not rebuild: %v", err)
	}
	store, err := openStore(f.root, f.deps.storeDependencies(), false)
	if err != nil {
		t.Fatal(err)
	}
	defer closeOpenCodeStore(t, store)
	td, err := store.OpenTask(id)
	if err != nil {
		t.Fatal(err)
	}
	defer closeOpenCodeTask(t, td)
	var run openCodeACPRun
	protocol, _, err := profile.OpenProtocol(sessionexpectation.FromRequest(&request), func(identity tasksession.SessionIdentity) error {
		run.recorded++
		return td.RecordProviderIdentity(identity)
	})
	if err != nil {
		t.Fatal(err)
	}
	run.outcome = fixtureturn.Require(t, td, meta.Predicate, stdout, func() error {
		return run.drive(protocol, f.session, stdout)
	})
	// An absent record is reported with its not-exist error; only that is
	// an observation rather than a failure.
	identity, absent, err := td.ReadProviderIdentityPresence()
	if err != nil && !absent {
		t.Fatal(err)
	}
	run.identity = identity
	if run.outcome.Verdict == task.VerdictCommitted {
		answer, readErr := os.ReadFile(filepath.Join(td.Dir, run.outcome.Payload.Basename))
		if readErr != nil {
			t.Fatal(readErr)
		}
		run.answer = string(answer)
	}
	return run
}

// drive starts protocol and feeds each stdout line until the first refusal;
// a stream the protocol accepted entirely is then completed. Refusals are
// observations of the run; only a failure to start or to read an outbound
// frame is an error.
func (r *openCodeACPRun) drive(protocol exectransport.Protocol, session, stdout string) error {
	frames, err := protocol.Start([]byte("follow-up brief"))
	if err != nil {
		return err
	}
	if err = r.observe(frames, session); err != nil {
		return err
	}
	for _, line := range strings.Split(strings.TrimSuffix(stdout, "\n"), "\n") {
		var update exectransport.InteractionUpdate
		update, r.receiveErr = protocol.Receive([]byte(line))
		if err = r.observe(update.Outbound, session); err != nil {
			return err
		}
		if r.receiveErr != nil {
			break
		}
	}
	if r.receiveErr == nil {
		r.completeErr = protocol.Complete()
	}
	return nil
}

func (r *openCodeACPRun) observe(frames [][]byte, session string) error {
	for _, frame := range frames {
		var request struct {
			Method string `json:"method"`
		}
		if err := json.Unmarshal(frame, &request); err != nil {
			return fmt.Errorf("outbound frame: %w", err)
		}
		if request.Method != "" {
			r.methods = append(r.methods, request.Method)
		}
		if bytes.Contains(frame, []byte(`"method":"session/resume","params":{"sessionId":"`+session+`"`)) {
			r.resumed = true
		}
	}
	return nil
}

// assertOpenCodeACPSuccessorCollection runs the successor's own protocol over
// a complete resumed turn: the exact session is persisted once by the
// protocol's recorder, and collection publishes the principal answer.
func assertOpenCodeACPSuccessorCollection(t *testing.T, f *outputUpgradeFixture, id string) {
	t.Helper()
	run := runOpenCodeACPSuccessorTask(t, f, id, acpstream.Stream(f.testCase.Mode, f.session, true))
	if !slices.Equal(run.methods, acpstream.ResumedTurn()) || !run.resumed || run.receiveErr != nil || run.completeErr != nil {
		t.Fatalf("successor protocol methods=%q resumed=%t receive=%v complete=%v", run.methods, run.resumed, run.receiveErr, run.completeErr)
	}
	if run.recorded != 1 || run.identity == nil || run.identity.Provider != upgradetarget.OpenCode || run.identity.ConversationID != f.session {
		t.Fatalf("successor protocol recorded %d identities, persisted identity present=%t", run.recorded, run.identity != nil)
	}
	if run.outcome.Verdict != task.VerdictCommitted || run.answer != upgradeevidence.Answer {
		t.Fatalf("successor collection: verdict=%q answer=%q diagnostics=%+v", run.outcome.Verdict, run.answer, run.outcome.Diagnostics)
	}
}

// TestOpenCodeACPSuccessorCollectionRequiresTheResumedTurn runs the
// successor's own protocol over evidence that never completed the resumed
// turn: a partial EOF, a refused resume, and a resume of another session.
// None opens a new session, only the exact session is ever persisted, and
// exit 0, a valid seal and answer-shaped text do not publish success.
func TestOpenCodeACPSuccessorCollectionRequiresTheResumedTurn(t *testing.T) {
	for _, testCase := range upgradetarget.OpenCodeMigrations(t, recordedrun.NativeV2Revision) {
		if testCase.Source.Version != "4" {
			continue
		}
		for name, failure := range openCodeACPResumeFailures(testCase.Mode) {
			t.Run(testCase.Mode+"/"+name, func(t *testing.T) {
				t.Parallel()
				f := newOutputUpgradeFixture(t, testCase)
				result := outputUpgradeEntryPoints()[0].run(f)
				if result.err != nil || result.response.TaskID == "" {
					t.Fatalf("successor was not created: %v", result.err)
				}
				run := runOpenCodeACPSuccessorTask(t, f, result.response.TaskID, failure.stream)
				failure.assert(t, f, run)
			})
		}
	}
}

// openCodeACPResumeFailure is one unfinished resumed turn and the protocol
// observation it requires.
type openCodeACPResumeFailure struct {
	stream string
	// methods and recorded are the exact requests sent and identities recorded.
	methods  []string
	recorded int
	// mismatch requires the protocol to refuse the stream as another session.
	mismatch bool
}

func openCodeACPResumeFailures(mode string) map[string]openCodeACPResumeFailure {
	return map[string]openCodeACPResumeFailure{
		"partial EOF": {stream: acpstream.Stream(mode, upgradetarget.OpenCodeSession, false), methods: acpstream.ResumedTurn(), recorded: 1},
		"refused resume": {
			stream:  acpstream.Initialize + "\n" + `{"jsonrpc":"2.0","id":2,"error":{"code":-32002,"message":"session not found"}}` + "\n",
			methods: acpstream.ResumedTurn()[:2],
		},
		"another session": {stream: acpstream.Stream(mode, openCodeOtherSession, true), methods: acpstream.ResumedTurn()[:2], mismatch: true},
	}
}

func (failure openCodeACPResumeFailure) assert(t *testing.T, f *outputUpgradeFixture, run openCodeACPRun) {
	t.Helper()
	if !slices.Equal(run.methods, failure.methods) || !run.resumed || run.recorded != failure.recorded {
		t.Fatalf("protocol methods=%q resumed=%t identities=%d, want %q and %d", run.methods, run.resumed, run.recorded, failure.methods, failure.recorded)
	}
	if (run.identity != nil) != (failure.recorded == 1) || (run.identity != nil && run.identity.ConversationID != f.session) {
		t.Fatalf("persisted identity present=%t, want only the exact recorded session", run.identity != nil)
	}
	if failure.mismatch != errors.Is(run.receiveErr, taskfault.ErrIdentityMismatch) || (!failure.mismatch && (run.receiveErr != nil || run.completeErr == nil)) {
		t.Fatalf("protocol receive=%v complete=%v, want the turn refused", run.receiveErr, run.completeErr)
	}
	if run.outcome.Verdict != task.VerdictRejected || run.answer != "" || len(run.outcome.Diagnostics) == 0 {
		t.Fatalf("verdict=%q diagnostics=%+v, want rejected", run.outcome.Verdict, run.outcome.Diagnostics)
	}
}

// TestOpenCodeRunSuccessorPreparesItsOwnACPRecord prepares the successor of
// each historical run record through the production catalog. It must be the
// ACP preparation of the recorded inputs, and the record it persists must
// reconstruct to the identical preparation.
func TestOpenCodeRunSuccessorPreparesItsOwnACPRecord(t *testing.T) {
	for _, revision := range recordedrun.Revisions() {
		for _, testCase := range upgradetarget.OpenCodeMigrations(t, revision) {
			t.Run(revision+"/"+testCase.Mode+"/v"+testCase.Source.Version, func(t *testing.T) {
				requireOpenCodeSuccessorOwnRecord(t, testCase)
			})
		}
	}
}

// requireOpenCodeSuccessorOwnRecord prepares the successor of testCase's
// historical record and reconstructs the ACP record that successor persists.
func requireOpenCodeSuccessorOwnRecord(t *testing.T, testCase upgradetarget.Case) {
	t.Helper()
	environment := providerinstall.Inert(t, testCase.Executable())
	request := upgradepreparation.SuccessorRequest(t, testCase)
	catalog := nativecatalog.New()
	predecessor := upgradepreparation.StoredRecord(t, catalog, testCase, request, testCase.Source, environment)
	candidate, err := catalog.SuccessorCandidate(request, predecessor, environment)
	if err != nil {
		t.Fatal(err)
	}
	profile := upgradepreparation.Admit(t, testCase, candidate)
	if !slices.Equal(profile.Plan.Arguments, []string{"acp"}) || !profile.Plan.Predicate.Equal(acppredicate.Current(t, testCase.Mode)) ||
		!slices.Equal(profile.Plan.Environment, predecessor.Environment) || !slices.Equal(profile.WritableRoots, predecessor.EffectiveConfig.Policy.WritableRoots) {
		t.Fatalf("successor argv=%q predicate=%+v is not the ACP preparation of the recorded inputs", profile.Plan.Arguments, profile.Plan.Predicate)
	}
	successor := upgradepreparation.Project(t, candidate, profile)
	own := tasktaskmeta.NewMeta(request, profile, supervisorref.SupervisorRef{}, "/runner", metarecord.RunnerOwnershipManaged, upgradetarget.Build)
	rebuilt, err := catalog.ExistingCandidate(request, own, environment)
	if err != nil {
		t.Fatal(err)
	}
	if again := upgradepreparation.Project(t, rebuilt, upgradepreparation.Admit(t, testCase, rebuilt)); !reflect.DeepEqual(successor, again) {
		t.Errorf("successor record reconstructs differently in: %s", strings.Join(upgradepreparation.Differences(successor, again), ", "))
	}
}

// An admitted acp-v1 ACP task keeps acp-v1 for reconstruction and replay,
// where its answer is all root text of the prompt. Its new exact-session
// successor resumes the recorded session under the current acp-v2 contract,
// whose answer is the final root message run.

const (
	openCodeACPProfileRevision = "opencode-acp-v1"
	// openCodeACPPreamble is the root message that precedes a tool call in
	// the final-run stream; only acp-v1 publishes it.
	openCodeACPPreamble = "I'll read the acceptance marker file."
)

// openCodeACPFreshTurn is the request sequence of one fresh ACP turn.
var openCodeACPFreshTurn = []string{"initialize", "session/new", "session/set_config_option", "session/prompt"}

// openCodeACPFinalRunStream is one complete ACP turn whose root answer has
// distinct messages: a preamble message, a read tool call, then the final
// message carrying the principal answer in two chunks. The opened session
// line serves both session/new and session/resume.
func openCodeACPFinalRunStream(mode, session string) string {
	update := func(body string) string {
		return fmt.Sprintf(`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":%q,"update":%s}}`, session, body)
	}
	chunk := func(id, text string) string {
		return update(fmt.Sprintf(`{"sessionUpdate":"agent_message_chunk","messageId":%q,"content":{"type":"text","text":%q}}`, id, text))
	}
	answer, split := upgradeevidence.Answer, len(upgradeevidence.Answer)/2
	lines := []string{
		acpstream.Initialize,
		fmt.Sprintf(`{"jsonrpc":"2.0","id":2,"result":{"sessionId":%q,"configOptions":[]}}`, session),
		fmt.Sprintf(`{"jsonrpc":"2.0","id":3,"result":{"configOptions":[{"id":"mode","currentValue":%q}]}}`, recordedrun.Agent(mode)),
		chunk("msg_preamble", openCodeACPPreamble),
		update(`{"sessionUpdate":"tool_call","toolCallId":"call_read","title":"read","kind":"read","status":"pending"}`),
		update(`{"sessionUpdate":"tool_call_update","toolCallId":"call_read","status":"completed"}`),
		chunk("msg_final", answer[:split]),
		chunk("msg_final", answer[split:]),
		`{"jsonrpc":"2.0","id":4,"result":{"stopReason":"end_turn"}}`,
	}
	return strings.Join(lines, "\n") + "\n"
}

// newOpenCodeACPV1Fixture is the shared output-upgrade fixture around a
// sealed, committed acp-v1 ACP predecessor instead of a historical run
// record.
func newOpenCodeACPV1Fixture(t *testing.T, mode string) *outputUpgradeFixture {
	t.Helper()
	f := initOutputUpgradeFixture(t, upgradetarget.Case{
		Name: "opencode " + mode + " acp-v1", Provider: upgradetarget.OpenCode, Mode: mode,
		Source: acppredicate.Previous(t, mode), Target: acppredicate.Current(t, mode), Revision: openCodeACPProfileRevision,
	})
	createOpenCodeACPV1Predecessor(t, f)
	return f
}

// createOpenCodeACPV1Predecessor admits the predecessor under acp-v1, runs
// its fresh turn through its own protocol on the canonical seal path, and
// requires collection to publish the acp-v1 whole-turn answer.
func createOpenCodeACPV1Predecessor(t *testing.T, f *outputUpgradeFixture) {
	t.Helper()
	store, err := taskdir.InitStoreWithPredicates(f.root, f.deps.Catalog.Registry())
	if err != nil {
		t.Fatal(err)
	}
	defer closeOpenCodeStore(t, store)
	brief := []byte("principal brief")
	if f.request, err = admissionrequest.BuildRequest(store.RootID, upgradetarget.PredecessorID, upgradetarget.OpenCode, f.workspace, f.testCase.RequestedConfig(), brief, nil); err != nil {
		t.Fatal(err)
	}
	profile := openCodeACPV1Profile(t, f)
	f.meta = tasktaskmeta.NewMeta(f.request, profile, f.supervisor.Binding(), f.runner, metarecord.RunnerOwnershipManaged, upgradetarget.Build)
	td, err := store.CreateTask(upgradetarget.PredecessorID, &f.request, brief, &f.meta)
	if err != nil {
		t.Fatal(err)
	}
	defer closeOpenCodeTask(t, td)
	f.session = upgradetarget.OpenCodeSession
	var run openCodeACPRun
	protocol, _, err := profile.OpenProtocol(tasksession.SessionExpectation{}, func(identity tasksession.SessionIdentity) error {
		run.recorded++
		return td.RecordProviderIdentity(identity)
	})
	if err != nil {
		t.Fatal(err)
	}
	stdout := openCodeACPFinalRunStream(f.testCase.Mode, f.session)
	outcome := fixtureturn.Require(t, td, f.meta.Predicate, stdout, func() error { return run.drive(protocol, f.session, stdout) })
	if !slices.Equal(run.methods, openCodeACPFreshTurn) || run.receiveErr != nil || run.completeErr != nil || run.recorded != 1 {
		t.Fatalf("predecessor protocol methods=%q receive=%v complete=%v identities=%d", run.methods, run.receiveErr, run.completeErr, run.recorded)
	}
	requireOpenCodeACPV1Answer(t, td, outcome)
}

// openCodeACPV1Profile reconstructs the stored acp-v1 record through the
// production catalog's stored-predicate preparation of a fresh ACP admission.
func openCodeACPV1Profile(t *testing.T, f *outputUpgradeFixture) PreparedProfile {
	t.Helper()
	fresh, err := f.deps.Catalog.Candidate(f.request, f.deps.Environment)
	if err != nil {
		t.Fatal(err)
	}
	current, err := fresh.Admit()
	if err != nil {
		t.Fatal(err)
	}
	seed := tasktaskmeta.NewMeta(f.request, current, f.supervisor.Binding(), f.runner, metarecord.RunnerOwnershipManaged, upgradetarget.Build)
	seed.Predicate = f.testCase.Source
	existing, err := f.deps.Catalog.ExistingCandidate(f.request, seed, f.deps.Environment)
	if err != nil {
		t.Fatalf("stored acp-v1 candidate: %v", err)
	}
	profile, err := existing.Admit()
	if err != nil {
		t.Fatalf("stored acp-v1 admission: %v", err)
	}
	if !profile.Plan.Predicate.Equal(f.testCase.Source) || !slices.Equal(profile.Plan.Arguments, []string{"acp"}) || profile.Protocol == nil ||
		profile.Identity != nil || !slices.Equal(profile.Plan.Environment, current.Plan.Environment) || !effectivepolicy.CompareEffectiveConfigs(profile.Effective, current.Effective) {
		t.Fatalf("acp-v1 record did not reconstruct as the ACP launch with its own predicate: argv=%q predicate=%+v", profile.Plan.Arguments, profile.Plan.Predicate)
	}
	return profile
}

// requireOpenCodeACPV1Answer requires the acp-v1 whole-turn answer: the
// preamble message followed by the final message.
func requireOpenCodeACPV1Answer(t *testing.T, td *taskdir.TaskDir, outcome *taskoutcome.OutcomeRecord) {
	t.Helper()
	if outcome.Verdict != task.VerdictCommitted {
		t.Fatalf("acp-v1 predecessor verdict=%q diagnostics=%+v", outcome.Verdict, outcome.Diagnostics)
	}
	answer, err := os.ReadFile(filepath.Join(td.Dir, outcome.Payload.Basename))
	if err != nil || string(answer) != openCodeACPPreamble+upgradeevidence.Answer {
		t.Fatalf("acp-v1 predecessor answer=%q err=%v, want the whole-turn answer", answer, err)
	}
}

// TestOpenCodeACPV1PredecessorContinuesUnderACPV2 creates the exact-session
// successor of a sealed acp-v1 predecessor in both modes through both public
// entry points.
func TestOpenCodeACPV1PredecessorContinuesUnderACPV2(t *testing.T) {
	for _, mode := range []string{config.ModeReadOnly, config.ModeWorkspaceWrite} {
		for _, entry := range outputUpgradeEntryPoints() {
			t.Run(mode+"/"+entry.name, func(t *testing.T) {
				t.Parallel()
				runOpenCodeACPV1Successor(t, newOpenCodeACPV1Fixture(t, mode), entry)
			})
		}
	}
}

func runOpenCodeACPV1Successor(t *testing.T, f *outputUpgradeFixture, entry outputUpgradeEntryPoint) {
	t.Helper()
	before := taskimage.Capture(t, f.root, upgradetarget.PredecessorID)
	result := entry.run(f)
	if result.code != 0 || result.err != nil || result.response.TaskRecord != "created" || result.response.TaskID == "" {
		t.Fatalf("%s did not create a successor: code=%d err=%v", entry.name, result.code, result.err)
	}
	assertOrdinarySubmissionCommandCount(t, f.commandLog, "add", 1)
	request, meta := readOutputUpgradeTask(t, f, result.response.TaskID)
	successorproof.Identity(t, f.testCase, f.session, request, meta)
	if !meta.Predicate.Equal(f.testCase.Target) || meta.EffectiveConfig.Policy == nil || meta.EffectiveConfig.Policy.ProfileRevision != openCodeACPProfileRevision {
		t.Fatalf("successor predicate=%+v, want the acp-v2 contract", meta.Predicate)
	}
	if !slices.Equal(meta.Environment, f.meta.Environment) || !effectivepolicy.CompareEffectiveConfigs(meta.EffectiveConfig, f.meta.EffectiveConfig) ||
		meta.RuntimePreflightSHA256 != f.meta.RuntimePreflightSHA256 {
		t.Fatalf("successor launch contract differs from the acp-v1 predecessor (environment %s)", selectorproof.Count(meta.Environment))
	}
	if rebuilt, err := prepareMatchedProfile(f.deps, f.root, request, meta); err != nil || !rebuilt.Plan.Predicate.Equal(f.testCase.Target) {
		t.Fatalf("persisted successor does not rebuild under acp-v2: err=%v", err)
	}
	assertOpenCodeACPSuccessorLaunch(t, f, request, meta)
	assertOpenCodeACPV2FinalRunCollection(t, f, result.response.TaskID)
	assertOpenCodeACPV1PredecessorRebuilds(t, f)
	if after := taskimage.Capture(t, f.root, upgradetarget.PredecessorID); !taskimage.Equal(before, after) {
		t.Error("predecessor bytes changed while creating or collecting its successor")
	}
}

// assertOpenCodeACPV2FinalRunCollection runs the successor's own protocol
// over a resumed turn with distinct root messages; acp-v2 publishes only the
// final message.
func assertOpenCodeACPV2FinalRunCollection(t *testing.T, f *outputUpgradeFixture, id string) {
	t.Helper()
	run := runOpenCodeACPSuccessorTask(t, f, id, openCodeACPFinalRunStream(f.testCase.Mode, f.session))
	if !slices.Equal(run.methods, acpstream.ResumedTurn()) || !run.resumed || run.receiveErr != nil || run.completeErr != nil {
		t.Fatalf("successor protocol methods=%q resumed=%t receive=%v complete=%v", run.methods, run.resumed, run.receiveErr, run.completeErr)
	}
	if run.recorded != 1 || run.identity == nil || run.identity.ConversationID != f.session {
		t.Fatalf("successor recorded %d identities, persisted identity present=%t", run.recorded, run.identity != nil)
	}
	if run.outcome.Verdict != task.VerdictCommitted || run.answer != upgradeevidence.Answer || len(run.outcome.Diagnostics) != 0 {
		t.Fatalf("successor collection: verdict=%q answer=%q diagnostics=%+v, want only the final message", run.outcome.Verdict, run.answer, run.outcome.Diagnostics)
	}
}

// assertOpenCodeACPV1PredecessorRebuilds requires the stored predecessor to
// rebuild under acp-v1 and its collection to keep the whole-turn answer,
// while collection under the current contract is refused.
func assertOpenCodeACPV1PredecessorRebuilds(t *testing.T, f *outputUpgradeFixture) {
	t.Helper()
	request, meta := readOutputUpgradeTask(t, f, upgradetarget.PredecessorID)
	rebuilt, err := prepareMatchedProfile(f.deps, f.root, request, meta)
	if err != nil || !meta.Predicate.Equal(f.testCase.Source) || !rebuilt.Plan.Predicate.Equal(f.testCase.Source) || !slices.Equal(rebuilt.Plan.Arguments, []string{"acp"}) {
		t.Fatalf("predecessor no longer rebuilds its acp-v1 contract: err=%v", err)
	}
	store, err := openStore(f.root, f.deps.storeDependencies(), false)
	if err != nil {
		t.Fatal(err)
	}
	defer closeOpenCodeStore(t, store)
	td, err := store.OpenTask(upgradetarget.PredecessorID)
	if err != nil {
		t.Fatal(err)
	}
	defer closeOpenCodeTask(t, td)
	outcome, cleanupErr, collectErr := td.Collect(f.testCase.Source)
	if err = errors.Join(cleanupErr, collectErr); err != nil || outcome == nil {
		t.Fatalf("predecessor collection under acp-v1: %v", err)
	}
	requireOpenCodeACPV1Answer(t, td, outcome)
	if _, cleanupErr, collectErr = td.Collect(f.testCase.Target); cleanupErr != nil || !errors.Is(collectErr, task.ErrIncompatiblePredicate) {
		t.Fatalf("predecessor collection under acp-v2 cleanup=%v error=%v, want %v", cleanupErr, collectErr, task.ErrIncompatiblePredicate)
	}
}

// TestOpenCodeACPSuccessorRefusesAnUnknownACPPredicate keeps the exact
// historical guard: an ACP record whose predicate is not exactly a registered
// ACP revision of its mode refuses its successor with the reconstruction's
// own error.
func TestOpenCodeACPSuccessorRefusesAnUnknownACPPredicate(t *testing.T) {
	for _, mode := range []string{config.ModeReadOnly, config.ModeWorkspaceWrite} {
		t.Run(mode, func(t *testing.T) {
			f := newOpenCodeACPV1Fixture(t, mode)
			altered := f.testCase.Source
			altered.SHA256 = strings.Repeat("1", len(altered.SHA256))
			other := config.ModeWorkspaceWrite
			if mode == other {
				other = config.ModeReadOnly
			}
			for name, reference := range map[string]predicateref.PredicateRef{"altered acp-v1 digest": altered, "other mode acp-v1": acppredicate.Previous(t, other)} {
				record := f.meta
				record.Predicate = reference
				_, existingErr := f.deps.Catalog.ExistingCandidate(f.request, record, f.deps.Environment)
				_, successorErr := f.deps.Catalog.SuccessorCandidate(f.request, record, f.deps.Environment)
				if existingErr == nil || successorErr == nil || existingErr.Error() != successorErr.Error() {
					t.Fatalf("%s: successor error=%v, reconstruction error=%v, want the same refusal", name, successorErr, existingErr)
				}
			}
		})
	}
}

// TestOpenCodeRefusedPermissionReachesTheCaller seals a read-only turn the way
// OpenCode 2.6.6 ended one after refused permissions, then reads it through the
// public commands. The interrupted case starts from the refusal an earlier
// Delegate published before it could record the outcome.
func TestOpenCodeRefusedPermissionReachesTheCaller(t *testing.T) {
	const sealed = "native protocol did not complete: OpenCode ACP turn did not end successfully: stopReason cancelled"
	const refusal = "provider-failed: seal_error: " + sealed
	for name, interrupted := range map[string]bool{"unpublished": false, "interrupted publication": true} {
		t.Run(name, func(t *testing.T) {
			root, id := sealRefusedOpenCodeTurn(t, sealed)
			if interrupted {
				if err := os.WriteFile(filepath.Join(root, "tasks", id, "publish.reject"), []byte(refusal), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			requireRefusedPermissionResponse(t, root, id, "collect", 4)
			requireRefusedPermissionResponse(t, root, id, "status", 0)
			if published, err := os.ReadFile(filepath.Join(root, "tasks", id, "publish.reject")); err != nil || string(published) != refusal {
				t.Fatalf("refusal=%q err=%v, want the unchanged %q", published, err, refusal)
			}
		})
	}
}

func requireRefusedPermissionResponse(t *testing.T, root, id, command string, wantCode int) {
	t.Helper()
	var stdout, stderr bytes.Buffer
	if code := Run([]string{"--root", root, command, id, "--json"}, &stdout, &stderr, Dependencies{}); code != wantCode || stderr.Len() != 0 {
		t.Fatalf("%s code=%d stdout=%q stderr=%q", command, code, stdout.String(), stderr.String())
	}
	var response controlresponse.Envelope
	if err := json.Unmarshal(stdout.Bytes(), &response); err != nil {
		t.Fatal(err)
	}
	if response.Publication != task.PublicationRejected.String() || len(response.Diagnostics) != 1 || response.Diagnostics[0].Code != "permission_refused" || response.Diagnostics[0].Event != 5 {
		t.Fatalf("%s publication=%q diagnostics=%+v", command, response.Publication, response.Diagnostics)
	}
	if !strings.HasPrefix(response.Error, "permission_refused: OpenCode asked for permission to read a file and run a command.") || strings.Contains(stdout.String(), "PRIVATE-CANARY") {
		t.Fatalf("%s error=%q", command, response.Error)
	}
}

// TestOpenCodeUnshownQuestionReachesTheCaller reads a turn that OpenCode
// finished after a question nobody could see through the public commands: the
// task succeeds, its answer is unchanged and the question is reported.
func TestOpenCodeUnshownQuestionReachesTheCaller(t *testing.T) {
	stream := acpstream.Stream(config.ModeReadOnly, upgradetarget.OpenCodeSession, false)
	answer := strings.LastIndex(strings.TrimSuffix(stream, "\n"), "\n") + 1
	stream = stream[:answer] + fmt.Sprintf(`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":%q,"update":{"sessionUpdate":"tool_call_update","toolCallId":"call_q","status":"failed","kind":"other","title":"question","rawInput":{"questions":[{"question":"PRIVATE-CANARY"}]},"rawOutput":{"error":"The question couldn't be shown to the user in this client. Continue without an answer: make reasonable assumptions and state them, or ask the user in your reply if you can't proceed."}}}}`+"\n", upgradetarget.OpenCodeSession) +
		stream[answer:] + `{"jsonrpc":"2.0","id":4,"result":{"stopReason":"end_turn"}}` + "\n"
	root, id := sealOpenCodeTurn(t, stream, "")
	for _, command := range []string{"collect", "status"} {
		requireUnshownQuestionResponse(t, root, id, command, int64(answer))
	}
	if payload, err := os.ReadFile(filepath.Join(root, "tasks", id, "result.txt")); err != nil || string(payload) != upgradeevidence.Answer {
		t.Fatalf("answer=%q err=%v", payload, err)
	}
}

// requireUnshownQuestionResponse expects one command to report success and the
// question at line 4 and offset, in JSON and in human output.
func requireUnshownQuestionResponse(t *testing.T, root, id, command string, offset int64) {
	t.Helper()
	var stdout, stderr bytes.Buffer
	if code := Run([]string{"--root", root, command, id, "--json"}, &stdout, &stderr, Dependencies{}); code != 0 || stderr.Len() != 0 {
		t.Fatalf("%s code=%d stdout=%q stderr=%q", command, code, stdout.String(), stderr.String())
	}
	var response controlresponse.Envelope
	if err := json.Unmarshal(stdout.Bytes(), &response); err != nil {
		t.Fatal(err)
	}
	reported := slices.ContainsFunc(response.Diagnostics, func(diagnostic outputdiagnostic.OutputDiagnostic) bool {
		return diagnostic.Code == "question_unshown" && diagnostic.Event == 4 && diagnostic.Offset == offset
	})
	if response.Publication != task.PublicationCommitted.String() || response.Error != "" || !reported || strings.Contains(stdout.String(), "PRIVATE-CANARY") {
		t.Fatalf("%s publication=%q error=%q diagnostics=%+v", command, response.Publication, response.Error, response.Diagnostics)
	}
	stdout.Reset()
	if code := Run([]string{"--root", root, command, id}, &stdout, &stderr, Dependencies{}); code != 0 || !strings.Contains(stdout.String(), "diagnostic code=question_unshown message=OpenCode reported that a question could not be shown") {
		t.Fatalf("%s human code=%d stdout=%q", command, code, stdout.String())
	}
}

// sealRefusedOpenCodeTurn stores a read-only task whose two parallel tool
// calls each asked for a permission before the turn ended.
func sealRefusedOpenCodeTurn(t *testing.T, sealError string) (root, id string) {
	t.Helper()
	stream := acpstream.Stream(config.ModeReadOnly, upgradetarget.OpenCodeSession, false)
	for index, kind := range []string{"read", "execute"} {
		stream += fmt.Sprintf(`{"jsonrpc":"2.0","id":%d,"method":"session/request_permission","params":{"sessionId":%q,"toolCall":{"toolCallId":"call_%d","title":"PRIVATE-CANARY","kind":%q},"options":[{"optionId":"once","kind":"allow_once"},{"optionId":"reject","kind":"reject_once"}]}}`+"\n", index, upgradetarget.OpenCodeSession, index, kind)
	}
	return sealOpenCodeTurn(t, stream+`{"jsonrpc":"2.0","id":4,"result":{"stopReason":"cancelled"}}`+"\n", sealError)
}

// sealOpenCodeTurn stores one sealed, uncollected read-only task with the
// given native stdout.
func sealOpenCodeTurn(t *testing.T, stream, sealError string) (root, id string) {
	t.Helper()
	reference := acppredicate.Current(t, config.ModeReadOnly)
	store, err := taskdir.InitStoreWithPredicates(filepath.Join(t.TempDir(), "state"), nativecatalog.New().Registry())
	if err != nil {
		t.Fatal(err)
	}
	closeStore := earlyclose.Register(t, "store", store)
	id = strings.Repeat("d", 32)
	td := recheckrecords.Create(t, store, id, recheckrecords.Source{Provider: upgradetarget.OpenCode, Reference: reference})
	closeTask := earlyclose.Register(t, "task", td)
	permit, err := td.PrepareStart(0)
	if err != nil {
		t.Fatal(err)
	}
	if err = errors.Join(permit.Consume(), td.RecordStarted(0), td.WriteRawFiles(stream, "")); err != nil {
		t.Fatal(errors.Join(err, permit.Release()))
	}
	_, err = td.Seal(exitrecord.InvocationStarted, 0, sealError, reference)
	if err = errors.Join(err, permit.Release()); err != nil {
		t.Fatal(err)
	}
	closeTask()
	closeStore()
	return store.Root, id
}
