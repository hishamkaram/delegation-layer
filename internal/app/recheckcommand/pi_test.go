package recheckcommand_test

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/pistream"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/recheckrecords"
	picontract "github.com/hishamkaram/delegation-layer/internal/provider/pi/contract"

	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/earlyclose"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/fixtureturn"

	execfixture "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/executable"

	"github.com/hishamkaram/delegation-layer/internal/app/nativecatalog"

	"github.com/hishamkaram/delegation-layer/internal/predicate"
	"github.com/hishamkaram/delegation-layer/internal/provider/pi"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	taskoutcome "github.com/hishamkaram/delegation-layer/internal/task/outcome"
	"github.com/hishamkaram/delegation-layer/internal/task/predicateref"
	taskrecheck "github.com/hishamkaram/delegation-layer/internal/task/recheck"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

// piConsumerRecheckSource resolves the exact prior fresh-default revision of
// mode (read-only v6, workspace-write v8) from Pi's own registration.
func piConsumerRecheckSource(t *testing.T, mode, version string) predicateref.PredicateRef {
	t.Helper()
	for _, interpreter := range pi.Registration().Interpreters {
		if reference := interpreter.Reference(); reference.Mode == mode && reference.Version == version {
			return reference
		}
	}
	t.Fatalf("Pi %s v%s is not registered", mode, version)
	return predicateref.PredicateRef{}
}

// acquirePiRecheckTask creates the historical task in a store rooted at
// stateRoot. Each handle's closer is registered the moment it is acquired;
// cleanups run in reverse, so the task closes before its store. The returned
// release closes both early, in that order.
func acquirePiRecheckTask(t *testing.T, registry predicate.Registry, source predicateref.PredicateRef, stateRoot string) (store *taskdir.Store, td *taskdir.TaskDir, release func()) {
	t.Helper()
	store, err := taskdir.InitStoreWithPredicates(stateRoot, registry)
	if err != nil {
		t.Fatal(err)
	}
	closeStore := earlyclose.Register(t, "store", store)
	td = recheckrecords.Create(t, store, strings.Repeat("f", 32), recheckrecords.Source{Provider: picontract.Provider, Reference: source})
	closeTask := earlyclose.Register(t, "task", td)
	return store, td, func() { closeTask(); closeStore() }
}

func sealedPiRecheckTask(t *testing.T, registry predicate.Registry, source predicateref.PredicateRef, stdout string) (root, taskID string, outcome *taskoutcome.OutcomeRecord) {
	t.Helper()
	store, td, release := acquirePiRecheckTask(t, registry, source, filepath.Join(t.TempDir(), "state"))
	outcome = fixtureturn.WithSession(t, td, picontract.Provider, pistream.Session, source, stdout)
	root, taskID = store.Root, td.TaskID
	release()
	return root, taskID, outcome
}

// TestPiConsumerRecheckFixtureReleasesLeaseAfterSealFailure injects a failure
// after the start lease is taken, exactly where a Fatal inside sealing would
// leave the lease held. SkipNow leaves the subtest through the same Goexit
// path as Fatal, so only the cleanups registered at acquisition can release
// the lease. A second handle proves the lease is observably held first.
func TestPiConsumerRecheckFixtureReleasesLeaseAfterSealFailure(t *testing.T) {
	registry := nativecatalog.New().Registry()
	source := piConsumerRecheckSource(t, picontract.ModeReadOnly, "6")
	stateRoot := filepath.Join(t.TempDir(), "state")
	t.Run("seal fails after the start lease", func(t *testing.T) {
		_, td, _ := acquirePiRecheckTask(t, registry, source, stateRoot)
		permit, err := td.PrepareStart(0)
		if err != nil {
			t.Fatal(err)
		}
		if err = permit.Consume(); err != nil {
			t.Fatal(err)
		}
		if released := piConsumerLeaseReleased(t, registry, stateRoot, td.TaskID); released {
			t.Fatal("lease probe cannot observe a held runner lease")
		}
		t.SkipNow()
	})
	if released := piConsumerLeaseReleased(t, registry, stateRoot, strings.Repeat("f", 32)); !released {
		t.Fatal("failed sealing retained the task handle or runner lease")
	}
	store, err := taskdir.OpenStoreWithPredicates(stateRoot, registry)
	if err != nil {
		t.Fatalf("store handle was retained after failed sealing: %v", err)
	}
	if err = store.Close(); err != nil {
		t.Fatal(err)
	}
}

// piConsumerLeaseReleased reports the runner lease state through fresh
// handles, which close before returning.
func piConsumerLeaseReleased(t *testing.T, registry predicate.Registry, stateRoot, taskID string) bool {
	t.Helper()
	store, err := taskdir.OpenStoreWithPredicates(stateRoot, registry)
	if err != nil {
		t.Fatal(err)
	}
	closeStore := earlyclose.Register(t, "probe store", store)
	defer closeStore()
	probe, err := store.OpenTask(taskID)
	if err != nil {
		t.Fatal(err)
	}
	closeProbe := earlyclose.Register(t, "probe task", probe)
	defer closeProbe()
	released, err := probe.RunnerLeaseReleased()
	if err != nil {
		t.Fatal(err)
	}
	return released
}

// piConsumerTaskFiles reads the sealed evidence and records a recheck must
// never change.
func piConsumerTaskFiles(t *testing.T, root, taskID string) map[string][]byte {
	t.Helper()
	files := map[string][]byte{}
	for _, name := range []string{"task.json", "meta.json", "provider.ref.json", "raw/stdout", "raw/stderr", "provider.exit", "outcome.json"} {
		data, err := os.ReadFile(filepath.Join(root, "tasks", taskID, name))
		if err != nil {
			t.Fatal(err)
		}
		files[name] = data
	}
	return files
}

func TestPiConsumerOfflineRecheck(t *testing.T) {
	registry := nativecatalog.New().Registry()
	settled := []string{`{"type":"agent_settled","aborted":false}`}
	abortedSettlement := []string{`{"type":"agent_settled","aborted":true}`}
	display := []string{`{"type":"session_info_changed","name":"renamed after settlement"}`}
	session := []string{pistream.SessionLine(pistream.Session)}
	cases := []struct {
		name       string
		stream     string
		wantCode   int
		wantAnswer string
	}{
		{name: "complete cycle", stream: pistream.Stream(session, pistream.Cycle(pistream.Answer), settled, display), wantAnswer: pistream.Answer},
		{name: "explicit abort", stream: pistream.Stream(session, pistream.Cycle(pistream.Answer), abortedSettlement, display), wantCode: 4},
		{name: "explicit retry failure in the active cycle", stream: pistream.Stream(session, pistream.RetryCycles(pistream.Answer, `{"type":"auto_retry_end","attempt":1,"success":false,"finalError":"gave up"}`), settled, display), wantCode: 4},
	}
	for _, mode := range pistream.Modes() {
		version := map[string]string{picontract.ModeReadOnly: "6", picontract.ModeWorkspaceWrite: "8"}[mode]
		source := piConsumerRecheckSource(t, mode, version)
		target := picontract.ReferenceForMode(mode)
		recovery, err := registry.ResolveRecovery(source)
		if err != nil || !recovery.Target().Equal(target) || target.Version != "10" {
			t.Fatalf("%s v%s recovery target=%+v err=%v want v10 %+v", mode, version, recovery, err, target)
		}
		for _, testCase := range cases {
			t.Run(mode+"/"+testCase.name, func(t *testing.T) {
				assertPiConsumerRecheck(t, registry, source, target, testCase.stream, testCase.wantCode, testCase.wantAnswer)
			})
		}
	}
}

func assertPiConsumerRecheck(t *testing.T, registry predicate.Registry, source, target predicateref.PredicateRef, stream string, wantCode int, wantAnswer string) {
	t.Helper()
	launched := filepath.Join(t.TempDir(), "provider-launched")
	cliDir := t.TempDir()
	execfixture.WriteExecutable(t, filepath.Join(cliDir, "pi"), "#!/bin/sh\n: > '"+launched+"'\n")
	t.Setenv("PATH", cliDir)
	root, taskID, original := sealedPiRecheckTask(t, registry, source, stream)
	if original.Verdict != task.VerdictRejected {
		t.Fatalf("source %s was not rejected by its own policy: %+v", source.Version, original)
	}
	before := piConsumerTaskFiles(t, root, taskID)

	first := runRecheckTestCommand(t, registry, root, taskID, "recheck", wantCode)
	assertPiConsumerRecheckResult(t, first, target, wantCode, wantAnswer)
	reportBefore := readPiConsumerReport(t, first)
	second := runRecheckTestCommand(t, registry, root, taskID, "recheck", wantCode)
	if !reflect.DeepEqual(first.Recheck, second.Recheck) || !reflect.DeepEqual(reportBefore, readPiConsumerReport(t, second)) {
		t.Fatalf("repeated recheck changed its assessment: first=%+v second=%+v", first.Recheck, second.Recheck)
	}
	if first.Recheck.SourcePredicate != source || first.Recheck.SourceEvidenceSHA256 != original.EvidenceSHA256 ||
		first.Recheck.SourceOutcomeSHA256 != taskdigest.ComputeSHA256(before["outcome.json"]) || first.Recheck.SourceSealSHA256 != taskdigest.ComputeSHA256(before["provider.exit"]) {
		t.Fatalf("report does not bind the exact source: %+v", first.Recheck)
	}
	if collect := runRecheckTestCommand(t, registry, root, taskID, "collect", 4); collect.Publication != task.PublicationRejected.String() {
		t.Fatalf("original rejection changed: %+v", collect)
	}
	after := piConsumerTaskFiles(t, root, taskID)
	if !reflect.DeepEqual(before, after) {
		t.Fatal("recheck changed sealed task evidence or the original outcome")
	}
	if _, err := os.Stat(launched); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("offline recheck launched a provider: %v", err)
	}
}

func assertPiConsumerRecheckResult(t *testing.T, response controlresponse.Envelope, target predicateref.PredicateRef, wantCode int, wantAnswer string) {
	t.Helper()
	if wantCode == 0 {
		assertRecoveredResponse(t, response, target, wantAnswer)
		return
	}
	recheck := response.Recheck
	if recheck == nil || recheck.Status != taskrecheck.RecheckStatusRejected || recheck.Target != target || recheck.Answer != nil || recheck.AnswerPath != "" {
		t.Fatalf("recheck did not reject without an answer: %+v", recheck)
	}
	if len(recheck.Diagnostics) != 1 || recheck.Diagnostics[0].Code != "provider_failed" {
		t.Fatalf("recheck diagnostics=%+v want provider_failed", recheck.Diagnostics)
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(recheck.ReportPath), "result.txt")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("rejected recheck published an answer: %v", err)
	}
}

func readPiConsumerReport(t *testing.T, response controlresponse.Envelope) []byte {
	t.Helper()
	data, err := os.ReadFile(response.Recheck.ReportPath)
	if err != nil {
		t.Fatal(err)
	}
	return data
}
