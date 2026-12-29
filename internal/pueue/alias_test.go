package pueue

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/pueue/configpath"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/migrationjournal"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/privatepath"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/queuefixture"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/recoverybinding"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/recoveryconfig"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/rootfixture"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/supervisorfixture"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/testsupport/fixturefiles"
	"github.com/hishamkaram/delegation-layer/internal/pueue/pathcontext"
	"github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	protocolconfig "github.com/hishamkaram/delegation-layer/internal/pueue/protocol/config"
	"github.com/hishamkaram/delegation-layer/internal/pueue/queueobservation"
	"github.com/hishamkaram/delegation-layer/internal/pueue/testsupport"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
)

func TestProbeSavedPrivateCompatibleHealthyAliasRemainsExact(t *testing.T) {
	f := newPreparedPrivateObservationPair(t)
	persistPreparedPrivateLegacyAlias(t, f)
	before := fixturefiles.Tree(t, f.stateRoot)
	called := 0
	client, err := ProbeSavedPrivateCompatible(t.Context(), f.stateRoot, f.legacy.Binding(), f.legacy.options, func(context.Context) (string, string, error) { called++; return "", "", errors.New("unused lookup") })
	closeSavedProbeTestClient(t, client, err)
	if err != nil || client == nil || called != 0 || client.RuntimeBinding() != f.legacy.Binding() {
		t.Fatalf("healthy exact alias changed: client=%t calls=%d err=%v", client != nil, called, err)
	}
	fixturefiles.AssertAfterProbe(t, f.stateRoot, before)
	supervisorfixture.AssertStarts(t, f.stateRoot, 1)
}

func TestProbeSavedPrivateCompatibleNeverUsesDThroughIncompleteGeneration(t *testing.T) {
	for _, pending := range []bool{false, true} {
		t.Run(map[bool]string{false: "alias", true: "migration"}[pending], func(t *testing.T) {
			f := newPreparedPrivateObservationPair(t)
			if pending {
				writePreparedPrivateQueue(t, f, true)
				err := migratePreparedPrivateWriter(t, f, f.successor)
				if !errors.Is(err, ErrPrivateSupervisorMigrationBusy) {
					t.Fatal(err)
				}
			} else {
				persistPreparedPrivateLegacyAlias(t, f)
			}
			binding := f.legacy.Binding()
			completed := completedPrivateSuccessorTestFixture{clientPath: binding.ClientExecutable, daemonPath: binding.DaemonExecutable}
			damageCompatibleProbePair(t, completed, "missing client")
			before := fixturefiles.Tree(t, f.stateRoot)
			called := 0
			client, err := ProbeSavedPrivateCompatible(t.Context(), f.stateRoot, binding, f.legacy.options, func(context.Context) (string, string, error) { called++; return "", "", nil })
			closeSavedProbeTestClient(t, client, err)
			if client != nil || err != nil || called != 0 {
				t.Fatalf("incomplete generation selected D: calls=%d err=%v", called, err)
			}
			fixturefiles.AssertAfterProbe(t, f.stateRoot, before)
			supervisorfixture.AssertStarts(t, f.stateRoot, 1)
		})
	}
}

func TestProbeSavedPrivateCompatiblePairFaultIsNotUnavailable(t *testing.T) {
	for _, fault := range []string{"stat loop", "directory", "config"} {
		t.Run(fault, func(t *testing.T) {
			f := newCompletedPrivateSuccessorTestFixture(t, true)
			prepareCompatibleProbeOperationalFault(t, f, fault)
			called := 0
			client, err := ProbeSavedPrivateCompatible(t.Context(), f.stateRoot, f.saved, f.options, func(context.Context) (string, string, error) { called++; return "", "", nil })
			closeSavedProbeTestClient(t, client, err)
			if err == nil || client != nil || called != 0 {
				t.Fatalf("operational fault became D fallback: calls=%d err=%v", called, err)
			}
		})
	}
}

func prepareCompatibleProbeOperationalFault(t *testing.T, f completedPrivateSuccessorTestFixture, fault string) {
	t.Helper()
	if fault == "config" {
		path := filepath.Join(f.stateRoot, privatepath.SupervisorDirectory, "pueue.yml")
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { fixturefiles.WriteBytes(t, path, data) })
		fixturefiles.WriteBytes(t, path, []byte("not: [yaml"))
		return
	}
	damageCompatibleProbePair(t, f, "missing client")
	if fault == "stat loop" {
		if err := os.Symlink(f.clientPath, f.clientPath); err != nil {
			t.Fatal(err)
		}
	} else {
		rootfixture.Directory(t, f.clientPath)
	}
	t.Cleanup(func() { fixturefiles.Remove(t, f.clientPath) })
}

func TestProbeSavedPrivateTaskObservationReadsEquivalentAliasAfterPrimaryRetarget(t *testing.T) {
	for _, edit := range []struct {
		name  string
		alias func(preparedPrivateObservationFixture) func([]byte) ([]byte, error)
	}{
		{name: "reserialized", alias: reserializedPreparedAlias},
		{name: "comment-only", alias: func(preparedPrivateObservationFixture) func([]byte) ([]byte, error) { return commentedPreparedAlias }},
	} {
		t.Run(edit.name, func(t *testing.T) {
			f, identity, _ := newDriftedCompatibleAliasProbe(t)
			rewritePreparedRecoveryAlias(t, f, edit.alias(f))
			before := fixturefiles.Tree(t, f.stateRoot)
			called := 0
			client, probeErr := ProbeSavedPrivateTaskObservation(t.Context(), f.stateRoot, f.legacy.Binding(), f.legacy.options, func(context.Context) (string, string, error) {
				called++
				return "", "", errors.New("same-generation alias must not select another installation")
			})
			t.Cleanup(func() { closeSavedProbeTestClient(t, client, probeErr) })
			if probeErr != nil || client == nil || called != 0 {
				t.Fatalf("validated equivalent alias was not ready after primary retarget: client=%t selector=%d err=%v", client != nil, called, probeErr)
			}
			if client.Binding() != f.legacy.Binding() || client.RuntimeBinding().ConfigPath != recoverybinding.ConfigPath(f.stateRoot) || client.RuntimeBinding().Endpoint != f.legacy.Binding().Endpoint || client.RuntimeBinding().ResolvedConfigSHA256 != f.legacy.Binding().ResolvedConfigSHA256 {
				t.Fatalf("alias probe changed the saved logical binding or transport: saved=%+v runtime=%+v", client.Binding(), client.RuntimeBinding())
			}
			observation, err := client.Reconcile(t.Context(), identity)
			if err != nil || !observation.Matched || observation.NumericTaskID != 42 || observation.State != protocol.StateQueued {
				t.Fatalf("validated alias lost its queued saved task: observation=%+v err=%v", observation, err)
			}
			assertDriftedCompatibleAliasStaysReadOnly(t, f, client)
			fixturefiles.AssertAfterProbe(t, f.stateRoot, before)
			supervisorfixture.AssertStarts(t, f.stateRoot, 1)
		})
	}
}

// Compose the existing finite daemon, actual Wait owner, canonical migration
// and alias writers. Only the primary endpoint changes; the saved alias keeps
// the old effective config and the migration stops at its real busy authorizer.
func newDriftedCompatibleAliasProbe(t *testing.T) (preparedPrivateObservationFixture, protocol.Identity, func()) {
	t.Helper()
	private := supervisorfixture.New(t)
	options := privateMigrationTestOptions(private.StateRoot, privateTestObservationTimeout)
	waitOwner, join := ownPrivateRecoveryDaemonWaits(t, private.StateRoot)
	options.DaemonWaitOwner = waitOwner
	options.WaitForPendingClose = true
	legacy := bindPrivateSetupForTest(t, private.StateRoot, private.ClientPath, private.DaemonPath, options)
	ownPrivateMigrationTestClient(t, legacy)
	configPath := legacy.Binding().ConfigPath
	err := WithBootstrapLockContext(t.Context(), private.StateRoot, func(ctx context.Context) error {
		if err := legacy.PersistPrivateRecoveryBindingContext(ctx, private.StateRoot); err != nil {
			return err
		}
		data := fixturefiles.Read(t, configPath)
		socket := strings.TrimPrefix(legacy.Binding().Endpoint, "unix:")
		changed, err := protocolconfig.ConfigWithSocketPath(data, filepath.Join(filepath.Dir(socket), "n"))
		if err != nil {
			return err
		}
		return os.WriteFile(configPath, changed, 0o600)
	})
	if err != nil {
		t.Fatal(err)
	}
	daemon := filepath.Join(filepath.Dir(private.DaemonPath), "alias-probe-successor-pueued")
	supervisorfixture.WriteExecutable(t, daemon, supervisorfixture.Daemon)
	successor := preparePrivateCandidateForTest(t, private.StateRoot, private.ClientPath, daemon, legacy.options)
	f := preparedPrivateObservationFixture{stateRoot: private.StateRoot, legacy: legacy, successor: successor}
	identity := writeCompletedPrivateRemovalTask(t, private.StateRoot)
	queuefixture.WriteStatus(t, filepath.Join(private.StateRoot, privatepath.SupervisorDirectory, "test-status.json"), identity.RootID, identity.TaskID, 42, protocol.StateQueued)
	if err = migratePreparedPrivateWriter(t, f, successor); !errors.Is(err, ErrPrivateSupervisorMigrationBusy) {
		t.Fatalf("fixture did not stop the canonical retargeted migration before shutdown: %v", err)
	}
	assertBusyPreparedPrivateObservation(t, f)
	return f, identity, join
}

func assertDriftedCompatibleAliasStaysReadOnly(t *testing.T, f preparedPrivateObservationFixture, client *Client) {
	t.Helper()
	binding := f.legacy.Binding()
	called := 0
	general, generalErr := ProbeSavedPrivateCompatible(t.Context(), f.stateRoot, binding, f.legacy.options, func(context.Context) (string, string, error) {
		called++
		return "", "", errors.New("general probe must not select through an incomplete alias")
	})
	closeSavedProbeTestClient(t, general, generalErr)
	if general != nil || generalErr != nil || called != 0 {
		t.Fatalf("task observation relaxed general readiness: client=%t selector=%d err=%v", general != nil, called, generalErr)
	}
	for _, reader := range preparedPrivateObservationReaders() {
		if observed, readErr := readPreparedPrivateGeneration(t, f, f.legacy, reader); readErr == nil {
			t.Fatalf("strict %s reader accepted a reserialized alias: %+v", reader.name, observed)
		}
	}
	err := WithBootstrapLockContext(t.Context(), f.stateRoot, func(ctx context.Context) error {
		_, mutationErr := client.SetPrivateDefaultParallelTasksWithBootstrapLock(ctx, f.stateRoot, 0)
		return mutationErr
	})
	if !errors.Is(err, ErrPrivateSupervisorTransitionIncomplete) {
		t.Fatalf("alias read gained default-group mutation authority: %v", err)
	}
}

func TestProbeSavedPrivateTaskObservationOlderBindingCannotUseEquivalentSuccessorAlias(t *testing.T) {
	f := newCompletedPrivateSuccessorTestFixture(t, true)
	primaryBefore := fixturefiles.Read(t, f.successor.ConfigPath)
	published, err := BindSaved(t.Context(), f.successor, f.options)
	if err != nil {
		closeSavedProbeTestClient(t, published, err)
		t.Fatal(err)
	}
	ownPrivateMigrationTestClient(t, published)
	if err = WithBootstrapLockContext(t.Context(), f.stateRoot, func(ctx context.Context) error {
		return published.PersistPrivateRecoveryBindingContext(ctx, f.stateRoot)
	}); err != nil {
		t.Fatal(err)
	}
	alias := preparedPrivateObservationFixture{stateRoot: f.stateRoot, legacy: published}
	rewritePreparedRecoveryAlias(t, alias, reserializedPreparedAlias(alias))
	if !slices.Equal(primaryBefore, fixturefiles.Read(t, f.successor.ConfigPath)) {
		t.Fatal("alias fixture changed the completed successor's primary config")
	}
	before := fixturefiles.Tree(t, f.stateRoot)
	called := 0
	client, err := ProbeSavedPrivateTaskObservation(t.Context(), f.stateRoot, f.saved, f.options, func(context.Context) (string, string, error) {
		called++
		return "", "", errors.New("older binding must not select through successor alias equivalence")
	})
	closeSavedProbeTestClient(t, client, err)
	if client != nil || err != nil || called != 0 {
		t.Fatalf("older saved binding gained successor alias observation or a hard refusal: client=%t selector=%d err=%v", client != nil, called, err)
	}
	fixturefiles.AssertAfterProbe(t, f.stateRoot, before)
	supervisorfixture.AssertStarts(t, f.stateRoot, 2)
}

func TestProbeSavedPrivateTaskObservationAliasSnapshotHoldsSharedLease(t *testing.T) {
	f, _, _ := newDriftedCompatibleAliasProbe(t)
	rewritePreparedRecoveryAlias(t, f, commentedPreparedAlias)
	before := fixturefiles.Tree(t, f.stateRoot)
	lockPath := filepath.Join(f.stateRoot, privatepath.SupervisorDirectory, "bootstrap.lock")
	var snapshots atomic.Int32
	options := f.legacy.options
	options.Observer = func(event protocol.CommandEvent) {
		if event.Stage != "entry" || !slices.Contains(event.Argv, "status") || !slices.Contains(event.Argv, recoverybinding.ConfigPath(f.stateRoot)) {
			return
		}
		// Probe the actual lock during the alias snapshot: EX must fail while
		// another SH succeeds. The helper releases every acquired native FD.
		state, err := privateLockStateOf(t.Context(), lockPath)
		if err != nil || state != privateLockShared {
			t.Errorf("alias snapshot escaped its shared generation owner: state=%s err=%v", state, err)
		}
		snapshots.Add(1)
	}
	client, err := ProbeSavedPrivateTaskObservation(t.Context(), f.stateRoot, f.legacy.Binding(), options, func(context.Context) (string, string, error) {
		return "", "", errors.New("same-generation alias snapshot must not select another pair")
	})
	closeSavedProbeTestClient(t, client, err)
	if err != nil || client == nil || snapshots.Load() != 1 {
		t.Fatalf("probe did not observe the alias under its actual snapshot lease: client=%t snapshots=%d err=%v", client != nil, snapshots.Load(), err)
	}
	if state, lockErr := privateLockStateOf(t.Context(), lockPath); lockErr != nil || state != privateLockFree {
		t.Fatalf("alias snapshot retained its generation lease after return: state=%s err=%v", state, lockErr)
	}
	fixturefiles.AssertAfterProbe(t, f.stateRoot, before)
	supervisorfixture.AssertStarts(t, f.stateRoot, 1)
}

func TestProbeSavedPrivateTaskObservationRefusesUnsafeDriftedAlias(t *testing.T) {
	for _, fault := range []string{"shutdown-requested", "shutdown-dispatched", "legacy-stopped", "unreadable-journal", "stopped-endpoint", "inequivalent-alias"} {
		t.Run(fault, func(t *testing.T) {
			f, _, join := newDriftedCompatibleAliasProbe(t)
			rewritePreparedRecoveryAlias(t, f, commentedPreparedAlias)
			switch fault {
			case "shutdown-requested", "shutdown-dispatched", "legacy-stopped":
				faultPreparedPrivateObservation(t, f, fault)
			case "unreadable-journal":
				withPreparedPrivateFaultLock(t, f, func() {
					fixturefiles.WriteBytes(t, migrationjournal.Path(filepath.Join(f.stateRoot, privatepath.SupervisorDirectory)), []byte("{"))
				})
			case "stopped-endpoint":
				join()
				supervisorfixture.RemoveDaemonState(t, f.stateRoot)
			case "inequivalent-alias":
				rewritePreparedRecoveryAlias(t, f, protocolconfig.ConfigWithFileEditMode)
			default:
				t.Fatalf("unknown alias fault %q", fault)
			}
			before := fixturefiles.Tree(t, f.stateRoot)
			called := 0
			client, err := ProbeSavedPrivateTaskObservation(t.Context(), f.stateRoot, f.legacy.Binding(), f.legacy.options, func(context.Context) (string, string, error) { called++; return "", "", nil })
			closeSavedProbeTestClient(t, client, err)
			if client != nil || called != 0 {
				t.Fatalf("unsafe %s alias became ready or selected another installation: client=%t selector=%d err=%v", fault, client != nil, called, err)
			}
			if fault == "unreadable-journal" && !errors.Is(err, protocol.ErrBinding) {
				t.Fatalf("unreadable journal lost its binding failure: %v", err)
			}
			fixturefiles.AssertAfterProbe(t, f.stateRoot, before)
			supervisorfixture.AssertStarts(t, f.stateRoot, 1)
		})
	}
}

// rewritePreparedRecoveryAlias replaces the alias bytes and records their new
// digest, so the alias stays record-consistent. Equivalence of the effective
// config, not who wrote the bytes, decides the task read.
func rewritePreparedRecoveryAlias(t *testing.T, fixture preparedPrivateObservationFixture, edit func([]byte) ([]byte, error)) {
	t.Helper()
	withPreparedPrivateFaultLock(t, fixture, func() {
		record, found, err := recoveryconfig.ReadBinding(fixture.stateRoot)
		if err != nil || !found {
			t.Fatalf("read recovery record: found=%t err=%v", found, err)
		}
		original := fixturefiles.Read(t, record.ConfigPath)
		data, err := edit(original)
		if err != nil {
			t.Fatal(err)
		}
		if bytes.Equal(data, original) {
			t.Fatal("alias edit left the raw bytes unchanged")
		}
		record.ConfigSHA256 = taskdigest.ComputeSHA256(data)
		fixturefiles.WriteBytes(t, record.ConfigPath, data)
		fixturefiles.WriteRecord(t, recoverybinding.RecordPath(fixture.stateRoot), record)
	})
}

func reserializedPreparedAlias(fixture preparedPrivateObservationFixture) func([]byte) ([]byte, error) {
	return func(data []byte) ([]byte, error) {
		return protocolconfig.ConfigWithSocketPath(data, strings.TrimPrefix(fixture.legacy.Binding().Endpoint, "unix:"))
	}
}

func commentedPreparedAlias(data []byte) ([]byte, error) {
	return append(data, []byte("\n# equivalent comment-only alias\n")...), nil
}

// readPreparedAliasTaskRow reads the saved task row through a client bound to
// the retained alias, the runtime a recovered saved-task reader uses.
func readPreparedAliasTaskRow(t *testing.T, fixture preparedPrivateObservationFixture, identity protocol.Identity) (queueobservation.Observation, error) {
	t.Helper()
	binding := fixture.legacy.Binding()
	client, _, found, err := recoverPrivateRecoveryBinding(t.Context(), fixture.stateRoot, binding, binding.ClientExecutable, binding.DaemonExecutable, fixture.legacy.options)
	if err != nil || !found || client == nil {
		t.Fatalf("recover prepared alias: found=%t client=%v err=%v", found, client, err)
	}
	t.Cleanup(func() {
		if closeErr := client.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	if client.RuntimeBinding().ConfigPath != recoverybinding.ConfigPath(fixture.stateRoot) {
		t.Fatal("reader did not use the retained recovery alias")
	}
	return client.ReconcileStatus(t.Context(), identity)
}

// An alias whose own bytes differ but resolve to the saved effective config
// serves the read-only task row, through both the saved and the alias runtime.
// The same state stays refused by every strict reader and by the mutator.
func TestPrivateTaskReadAcceptsEquivalentRecoveryAlias(t *testing.T) {
	cases := map[string]func(preparedPrivateObservationFixture) func([]byte) ([]byte, error){
		"reserialized": reserializedPreparedAlias,
		"comment-only": func(preparedPrivateObservationFixture) func([]byte) ([]byte, error) { return commentedPreparedAlias },
	}
	for name, edit := range cases {
		t.Run(name, func(t *testing.T) {
			fixture, identity := newPreparedPrivateTaskStatus(t)
			rewritePreparedRecoveryAlias(t, fixture, edit(fixture))
			for runtime, read := range map[string]func() (queueobservation.Observation, error){
				"saved": func() (queueobservation.Observation, error) {
					return fixture.legacy.ReconcileStatus(t.Context(), identity)
				},
				"alias": func() (queueobservation.Observation, error) { return readPreparedAliasTaskRow(t, fixture, identity) },
			} {
				if observation, err := read(); err != nil || !observation.Matched || observation.NumericTaskID != 42 {
					t.Fatalf("%s runtime lost the equivalent alias task row: %+v err=%v", runtime, observation, err)
				}
			}
			assertPreparedPrivateObservationIncomplete(t, fixture)
			assertBusyPreparedPrivateObservation(t, fixture)
			before := fixturefiles.Tree(t, fixture.stateRoot)
			for _, reader := range preparedPrivateObservationReaders() {
				if binding, err := readPreparedPrivateGeneration(t, fixture, fixture.legacy, reader); err == nil {
					t.Errorf("strict %s reader accepted a changed alias: %+v", reader.name, binding)
				}
			}
			assertPreparedPrivateObservationUnchanged(t, fixture, before)
		})
	}
}

type inequivalentAliasCase struct {
	fault  func(*testing.T, preparedPrivateObservationFixture)
	causes []error
	detail string
}

// An alias that is not the saved effective config, or any changed fence,
// refuses the task row with its own cause and changes no state.
func TestPrivateTaskReadRefusesInequivalentRecoveryAlias(t *testing.T) {
	cases := map[string]inequivalentAliasCase{
		"effective config changed": {causes: []error{protocol.ErrPrivateSupervisorMigrationRequired}, fault: func(t *testing.T, fixture preparedPrivateObservationFixture) {
			rewritePreparedRecoveryAlias(t, fixture, protocolconfig.ConfigWithFileEditMode)
		}},
		"endpoint changed": {causes: []error{protocol.ErrBinding}, detail: "socket path changed", fault: func(t *testing.T, fixture preparedPrivateObservationFixture) {
			rewritePreparedRecoveryAlias(t, fixture, func(data []byte) ([]byte, error) {
				return protocolconfig.ConfigWithSocketPath(data, filepath.Join(fixture.stateRoot, privatepath.SupervisorDirectory, "run", "other.sock"))
			})
		}},
		"corrupt bytes": {causes: []error{protocol.ErrBinding}, detail: "legacy recovery config changed", fault: func(t *testing.T, fixture preparedPrivateObservationFixture) {
			withPreparedPrivateFaultLock(t, fixture, func() { faultPreparedPrivateRecoveryMetadata(t, fixture.stateRoot, "corrupt-recovery-alias") })
		}},
		"foreign identity": {causes: []error{protocol.ErrPrivateSupervisorMigrationRequired}, fault: func(t *testing.T, fixture preparedPrivateObservationFixture) {
			withPreparedPrivateFaultLock(t, fixture, func() { faultPreparedPrivateRecoveryMetadata(t, fixture.stateRoot, "foreign-recovery") })
		}},
		"pending alias publication": {causes: []error{protocol.ErrPrivateSupervisorMigrationRequired}, fault: func(t *testing.T, fixture preparedPrivateObservationFixture) {
			rewritePreparedRecoveryAlias(t, fixture, commentedPreparedAlias)
			withPreparedPrivateFaultLock(t, fixture, func() {
				fixturefiles.WriteBytes(t, recoverybinding.PendingRecordPath(fixture.stateRoot), []byte("{}"))
			})
		}},
		"shutdown requested": {causes: []error{protocol.ErrPrivateSupervisorMigrationRequired}, fault: func(t *testing.T, fixture preparedPrivateObservationFixture) {
			rewritePreparedRecoveryAlias(t, fixture, commentedPreparedAlias)
			faultPreparedPrivateObservation(t, fixture, "shutdown-requested")
		}},
	}
	for name, testCase := range cases {
		t.Run(name, func(t *testing.T) {
			fixture, identity := newPreparedPrivateTaskStatus(t)
			testCase.fault(t, fixture)
			before := fixturefiles.Tree(t, fixture.stateRoot)
			observation, err := fixture.legacy.ReconcileStatus(t.Context(), identity)
			if err == nil || observation.Matched {
				t.Fatalf("inequivalent alias served the task row: %+v err=%v", observation, err)
			}
			for _, cause := range testCase.causes {
				if !errors.Is(err, cause) {
					t.Fatalf("refusal = %v lost its cause %v", err, cause)
				}
			}
			if testCase.detail != "" && !strings.Contains(err.Error(), testCase.detail) {
				t.Fatalf("refusal = %v, want the %q cause", err, testCase.detail)
			}
			assertPreparedPrivateObservationUnchanged(t, fixture, before)
			assertRefusedPrivateStatusCache(t, fixture.stateRoot, nil)
		})
	}
}

// homeRelativePreparedAlias rewrites every shared path of the alias as a
// home-relative "~/" path from savedHome. Under the saved context it names the
// same private paths; under any other home it names different ones.
func homeRelativePreparedAlias(t *testing.T, savedHome string) func([]byte) ([]byte, error) {
	return func(data []byte) ([]byte, error) {
		lines := strings.Split(string(data), "\n")
		rewritten := 0
		for index, line := range lines {
			key, value, found := strings.Cut(line, ": ")
			switch strings.TrimSpace(key) {
			case "pueue_directory", "runtime_directory", "alias_file", "unix_socket_path", "pid_path", "shared_secret_path":
			default:
				continue
			}
			absolute, err := strconv.Unquote(value)
			if !found || err != nil || !filepath.IsAbs(absolute) {
				return nil, fmt.Errorf("alias %s is not a quoted absolute path: %q", key, value)
			}
			relative, err := filepath.Rel(savedHome, absolute)
			if err != nil {
				return nil, err
			}
			lines[index] = key + ": " + strconv.Quote("~/"+relative)
			rewritten++
		}
		if rewritten != 6 {
			t.Fatalf("rewrote %d alias paths, want all 6 shared paths", rewritten)
		}
		return []byte(strings.Join(lines, "\n")), nil
	}
}

// resolvePreparedAliasDigest resolves the alias's own bytes with the canonical
// parser and resolver under resolution.
func resolvePreparedAliasDigest(t *testing.T, root string, resolution pathcontext.Context) (configpath.Resolved, string) {
	t.Helper()
	config, err := protocolconfig.ParseConfig(fixturefiles.Read(t, recoverybinding.ConfigPath(root)))
	if err != nil {
		t.Fatal(err)
	}
	resolved, err := configpath.Resolve(config, resolution)
	if err != nil {
		t.Fatal(err)
	}
	digest, err := resolved.Digest()
	if err != nil {
		t.Fatal(err)
	}
	return resolved, digest
}

// foreignResolution is the saved context moved to another home, with every
// home-derived directory moved with it.
func foreignResolution(t *testing.T, saved pathcontext.Context) pathcontext.Context {
	t.Helper()
	home := testsupport.CanonicalTemp(t)
	foreign := saved
	foreign.Home = home
	foreign.DataLocalDirectory = filepath.Join(home, ".local", "share")
	foreign.ConfigDirectory = filepath.Join(home, ".config")
	foreign.RuntimeDirectory = filepath.Join(home, "run")
	return foreign
}

// newHomeRelativePreparedAlias prepares an alias whose paths depend on the
// resolver home, and proves its same bytes resolve to the saved effective
// config under the recorded saved context but differently under another. The
// fixture's saved home is the parent of every canonical test directory, so the
// private paths sit below it.
func newHomeRelativePreparedAlias(t *testing.T) (preparedPrivateObservationFixture, protocol.Identity, pathcontext.Context) {
	t.Helper()
	t.Setenv("HOME", filepath.Dir(testsupport.CanonicalTemp(t)))
	fixture, identity := newPreparedPrivateTaskStatus(t)
	saved := fixture.legacy.Binding()
	resolution, present, err := pathcontext.FromBinding(saved)
	if err != nil || !present {
		t.Fatalf("saved binding has no recorded resolution: present=%t err=%v", present, err)
	}
	rewritePreparedRecoveryAlias(t, fixture, homeRelativePreparedAlias(t, resolution.Home))
	foreign := foreignResolution(t, resolution)
	savedResolved, savedDigest := resolvePreparedAliasDigest(t, fixture.stateRoot, resolution)
	foreignResolved, foreignDigest := resolvePreparedAliasDigest(t, fixture.stateRoot, foreign)
	if savedDigest != saved.ResolvedConfigSHA256 || foreignDigest == savedDigest || foreignResolved.PueueDirectory == savedResolved.PueueDirectory {
		t.Fatalf("alias bytes are not resolver-sensitive: saved=%s foreign=%s want saved=%s", savedDigest, foreignDigest, saved.ResolvedConfigSHA256)
	}
	return fixture, identity, foreign
}

// savedPreparedClient rebuilds the saved-binding client, as status readers do,
// so it runs under the binding's recorded resolution context.
func savedPreparedClient(t *testing.T, fixture preparedPrivateObservationFixture) *Client {
	t.Helper()
	client, err := NewClient(fixture.legacy.Binding(), fixture.legacy.options)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := client.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	return client
}

// A resolver-sensitive alias stays readable after the ambient HOME and XDG
// directories change: the task read resolves it under the recorded saved
// context, through both the saved and the recovered-alias runtime.
func TestPrivateTaskReadResolvesAliasUnderSavedContext(t *testing.T) {
	fixture, identity, foreign := newHomeRelativePreparedAlias(t)
	t.Setenv("HOME", foreign.Home)
	t.Setenv("XDG_DATA_HOME", foreign.DataLocalDirectory)
	t.Setenv("XDG_CONFIG_HOME", foreign.ConfigDirectory)
	t.Setenv("XDG_RUNTIME_DIR", foreign.RuntimeDirectory)
	saved := savedPreparedClient(t, fixture)
	for runtime, read := range map[string]func() (queueobservation.Observation, error){
		"saved": func() (queueobservation.Observation, error) { return saved.ReconcileStatus(t.Context(), identity) },
		"alias": func() (queueobservation.Observation, error) { return readPreparedAliasTaskRow(t, fixture, identity) },
	} {
		if observation, err := read(); err != nil || !observation.Matched || observation.NumericTaskID != 42 {
			t.Fatalf("%s runtime lost the alias under ambient drift: %+v err=%v", runtime, observation, err)
		}
	}
	assertPreparedPrivateObservationIncomplete(t, fixture)
	assertBusyPreparedPrivateObservation(t, fixture)
}

// The same alias bytes under a foreign recorded context, with the logical
// identity unchanged, resolve outside the private base. The task read refuses
// with the private-path isolation fence and changes no state or cache.
func TestPrivateTaskReadRefusesAliasUnderForeignRecordedContext(t *testing.T) {
	fixture, identity, foreign := newHomeRelativePreparedAlias(t)
	withPreparedPrivateFaultLock(t, fixture, func() {
		record, found, err := recoveryconfig.ReadBinding(fixture.stateRoot)
		if err != nil || !found {
			t.Fatalf("read recovery record: found=%t err=%v", found, err)
		}
		before := record.Supervisor
		pathcontext.SetBinding(&record.Supervisor, foreign)
		if !supervisorref.SameSupervisorIdentity(record.Supervisor, before) {
			t.Fatal("foreign context changed the alias's logical identity")
		}
		fixturefiles.WriteRecord(t, recoverybinding.RecordPath(fixture.stateRoot), record)
	})
	before := fixturefiles.Tree(t, fixture.stateRoot)
	observation, err := savedPreparedClient(t, fixture).ReconcileStatus(t.Context(), identity)
	if err == nil || observation.Matched || !errors.Is(err, protocol.ErrConfiguration) || !strings.Contains(err.Error(), "private path escapes base") {
		t.Fatalf("foreign recorded context served the task row: %+v err=%v", observation, err)
	}
	assertPreparedPrivateObservationUnchanged(t, fixture, before)
	assertRefusedPrivateStatusCache(t, fixture.stateRoot, nil)
}
