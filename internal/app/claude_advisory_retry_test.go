package app

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	admissionprofile "github.com/hishamkaram/delegation-layer/internal/admission/profile"
	admissionrequest "github.com/hishamkaram/delegation-layer/internal/admission/request"
	"github.com/hishamkaram/delegation-layer/internal/app/commandinput"
	"github.com/hishamkaram/delegation-layer/internal/app/nativecatalog"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/scratchdir"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/testfile"
	"github.com/hishamkaram/delegation-layer/internal/config"
	claudecontract "github.com/hishamkaram/delegation-layer/internal/provider/claude/contract"
	providercli "github.com/hishamkaram/delegation-layer/internal/provider/cli"
	providercontract "github.com/hishamkaram/delegation-layer/internal/provider/contract"
	providerinspection "github.com/hishamkaram/delegation-layer/internal/provider/inspection"
	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	pueuefixture "github.com/hishamkaram/delegation-layer/internal/pueue/testsupport"
	execfixture "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/executable"
	supervisorfixturepaths "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/paths"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	"github.com/hishamkaram/delegation-layer/internal/task/metarecord"
	"github.com/hishamkaram/delegation-layer/internal/task/predicateref"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	taskrequest "github.com/hishamkaram/delegation-layer/internal/task/request"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	tasktaskmeta "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/taskmeta"
	"github.com/hishamkaram/delegation-layer/internal/testutil/resourcecheck"
)

// baselineClaudePrintReferences are the print references the baseline
// release (0b5a725) admitted fresh tasks under, pinned by their digests. They
// are the frozen advisory revisions now.
var baselineClaudePrintReferences = map[string]struct{ version, sha256 string }{
	config.ModeReadOnly:       {version: "native-permissions-v5", sha256: "a4f38219dcb1a105cf20c75f54341effde2310b6a15f61665a3b597eaa205fa8"},
	config.ModeWorkspaceWrite: {version: "native-permissions-v6", sha256: "7b64659e74a5b11e4717b5f942efa577544c2dd0730479e0f47a05ff0402bd8b"},
}

// TestSameIDDispatchRecoversUnsubmittedBaselineClaudePrintTask retries, with
// the same dispatch ID, a print task that the baseline release admitted but
// never submitted, after the CLI was updated without changing its
// capabilities. The retry must pass the recorded-profile gate and proceed to
// submission without launching the provider or rewriting the record. The
// hermetic supervisor is inert, so submission itself is not completed here.
func TestSameIDDispatchRecoversUnsubmittedBaselineClaudePrintTask(t *testing.T) {
	for _, mode := range []string{config.ModeReadOnly, config.ModeWorkspaceWrite} {
		t.Run(mode, func(t *testing.T) { testBaselineClaudePrintRetry(t, mode) })
	}
}

// baselineClaudePrintTask is one unsubmitted task recorded as the baseline
// release admitted it, in a state root whose claude CLI logs every call.
type baselineClaudePrintTask struct {
	store                *taskdir.Store
	td                   *taskdir.TaskDir
	request              taskspec.TaskRecord
	brief                []byte
	runner               string
	nativeLog            string
	supervisorExecutable string
}

func newBaselineClaudePrintTask(t *testing.T, mode string) *baselineClaudePrintTask {
	t.Helper()
	home, err := os.UserHomeDir()
	if err != nil {
		t.Fatal(err)
	}
	// Provider writable roots include /tmp, and placement rejects a state root
	// inside them, so the state root lives under the user's home.
	base, err := filepath.EvalSymlinks(scratchdir.New(t, home, ".delegate-advisory-retry-"))
	if err != nil {
		t.Fatal(err)
	}
	cliDir, workspace := supervisorfixturepaths.CanonicalTempDir(t), filepath.Join(base, "workspace")
	if err = os.MkdirAll(workspace, 0o700); err != nil {
		t.Fatal(err)
	}
	f := &baselineClaudePrintTask{brief: []byte("baseline brief"), runner: filepath.Join(base, "delegate-run"), nativeLog: filepath.Join(cliDir, "native.log")}
	supervisor, _, _, _ := newOrdinarySubmissionReceiptSupervisor(t)
	f.supervisorExecutable = supervisor.Binding().ClientExecutable
	t.Cleanup(func() {
		if closeErr := supervisor.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	execfixture.WriteExecutable(t, filepath.Join(cliDir, "claude"), fmt.Sprintf("#!/bin/sh\nprintf '%%s\\n' \"$*\" >> '%s'\nprintf '%%s\\n' 'Usage: --print'\n", f.nativeLog))
	execfixture.WriteExecutable(t, f.runner, "custom runner")
	t.Setenv("HOME", cliDir)
	t.Setenv("PATH", cliDir)
	if f.store, err = taskdir.InitStoreWithPredicates(filepath.Join(base, "state"), nativecatalog.New().Registry()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := f.store.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	if f.request, err = admissionrequest.BuildRequest(f.store.RootID, strings.Repeat("a", 32), claudecontract.Provider, workspace, taskrequest.TaskConfig{Permission: mode, Budget: "1m0s"}, f.brief, nil); err != nil {
		t.Fatal(err)
	}
	meta := baselineClaudePrintMeta(t, f.request, mode)
	meta.RunnerExecutable, meta.RunnerOwnership = f.runner, metarecord.RunnerOwnershipCustom
	if f.td, err = f.store.CreateTask(f.request.TaskID, &f.request, f.brief, &meta); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := f.td.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	return f
}

func testBaselineClaudePrintRetry(t *testing.T, mode string) {
	t.Helper()
	f := newBaselineClaudePrintTask(t, mode)
	before := testfile.Read(t, filepath.Join(f.td.Dir, "meta.json"))
	result := dispatch(Arguments{Values: commandinput.Values{Root: f.store.Root, TaskID: f.request.TaskID, Provider: f.request.Provider, Cwd: f.request.CanonicalCwd, Config: f.request.RequestedConfig, BriefBytes: f.brief, Runner: f.runner}},
		Dependencies{ResourceChecker: resourcecheck.Clear(), Environment: os.Environ(), InitialSupervisorExecutable: f.supervisorExecutable})
	// The recorded profile gate refuses an unmatched capability digest with an
	// identity mismatch. Passing it, the retry reaches submission, where the
	// inert recorded supervisor refuses its binding.
	if errors.Is(result.err, taskfault.ErrIdentityMismatch) || !errors.Is(result.err, queueprotocol.ErrBinding) {
		t.Fatalf("same-ID retry did not pass the recorded profile gate: code=%d err=%v", result.code, result.err)
	}
	if !bytes.Equal(testfile.Read(t, filepath.Join(f.td.Dir, "meta.json")), before) {
		t.Fatal("retry rewrote the admitted record")
	}
	if data, readErr := os.ReadFile(f.nativeLog); !errors.Is(readErr, os.ErrNotExist) {
		t.Fatalf("retry invoked the provider CLI: %q %v", data, readErr)
	}
	for _, name := range []string{"provider.start", "provider.started.json", "outcome.json"} {
		if _, statErr := os.Stat(filepath.Join(f.td.Dir, name)); !errors.Is(statErr, os.ErrNotExist) {
			t.Fatalf("retry created %s: %v", name, statErr)
		}
	}
}

// baselineClaudePrintMeta records the task as the baseline release admitted
// it: its then-current print reference and the pending capability digest of
// its --print-only probe, built by the shared provider constructor. The
// launch scope and native policy do not depend on the reference.
func baselineClaudePrintMeta(t *testing.T, request taskspec.TaskRecord, mode string) metarecord.MetaRecord {
	t.Helper()
	candidate, err := nativecatalog.New().Candidate(request, os.Environ())
	if err != nil {
		t.Fatal(err)
	}
	profile, err := admissionprofile.ProfileForAdmission(candidate, request, true)
	if err != nil {
		t.Fatal(err)
	}
	cli, err := providercli.LocateCLIPath(profile.Plan.Executable)
	if err != nil {
		t.Fatal(err)
	}
	definition, err := providerinspection.NewRuntimeInspectionDefinition(cli, request.CanonicalCwd, profile.Plan.Environment, providercontract.RuntimeCapability{RequiredFlags: []string{"--print"}})
	if err != nil {
		t.Fatal(err)
	}
	capability, err := providerinspection.RuntimeCapabilityDigest(definition)
	if err != nil {
		t.Fatal(err)
	}
	// The recorded supervisor is inert: retry submission binds it only after
	// the recorded profile has been reconstructed and matched.
	supervisor := supervisorref.SupervisorRef{
		ClientExecutable: "/tmp/app-pueue", ClientSHA256: taskdigest.ComputeSHA256([]byte("app-test")), ResolvedConfigSHA256: taskdigest.ComputeSHA256([]byte("app-test")),
		ConfigPath: "/tmp/app-pueue.yml", ConfigDigest: taskdigest.ComputeSHA256([]byte("app-test")), Endpoint: "unix:/tmp/app-pueue.sock", ObservedVersion: pueuefixture.FixtureVersion,
	}
	meta := tasktaskmeta.NewMeta(request, profile, supervisor, "", "", "app-test")
	baseline := baselineClaudePrintReferences[mode]
	meta.Predicate = registeredReadOnlyOrWriteReference(t, claudecontract.Provider, mode, baseline.version)
	if meta.Predicate.SHA256 != baseline.sha256 {
		t.Fatalf("%s %s digest=%s, want the baseline admission reference", mode, baseline.version, meta.Predicate.SHA256)
	}
	meta.RuntimePreflightSHA256 = capability
	return meta
}

// registeredReadOnlyOrWriteReference selects the registered reference with
// this exact provider, mode, and version from the production catalog.
func registeredReadOnlyOrWriteReference(t *testing.T, provider, mode, version string) predicateref.PredicateRef {
	t.Helper()
	registration, err := nativecatalog.New().Lookup(provider)
	if err != nil {
		t.Fatal(err)
	}
	for _, interpreter := range registration.Interpreters {
		if reference := interpreter.Reference(); reference.Mode == mode && reference.Version == version {
			return reference
		}
	}
	t.Fatalf("%s %s predicate %s is not registered", provider, mode, version)
	return predicateref.PredicateRef{}
}
