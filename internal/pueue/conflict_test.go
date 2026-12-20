package pueue

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/generationfixture"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/identityrecord"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/privatepath"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/publicationfixture"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/recordfile"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/recoverybinding"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/recoveryconfig"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/testsupport/fixturefiles"
	"github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/pueue/recoveryalias"
	"github.com/hishamkaram/delegation-layer/internal/pueue/recoveryfault"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
)

// Reproduce a publisher that stopped just after linking the journal or the
// final binding. The next lock owner must prove what is visible before
// publishing either final file or discarding the only replay authority.
func TestPrivateRecoveryPublicationProvesReplayBeforeEffects(t *testing.T) {
	for _, winner := range []bool{false, true} {
		t.Run(map[bool]string{false: "pending", true: "winner"}[winner], func(t *testing.T) {
			f := newGenerationGuardFixture(t)
			replay := func() error {
				return WithBootstrapLockContext(t.Context(), f.root, func(ctx context.Context) error {
					return f.client.PersistPrivateRecoveryBindingContext(ctx, f.root)
				})
			}
			unblock := interruptPrivateRecoveryPublication(t, f, winner)
			pending := fixturefiles.Read(t, recoverybinding.PendingRecordPath(f.root))
			staged := fixturefiles.Read(t, recoverybinding.PendingConfigPath(f.root))
			final, found := fixturefiles.Snapshot(t, recoverybinding.RecordPath(f.root))
			if found != winner {
				t.Fatal("publication interrupted at the wrong commit point")
			}
			err := replay()
			unblock()
			publicationfixture.AssertUnacknowledged(t, "replay legacy recovery", err)
			fixturefiles.AssertUnchanged(t, recoverybinding.PendingRecordPath(f.root), pending, true)
			fixturefiles.AssertUnchanged(t, recoverybinding.PendingConfigPath(f.root), staged, true)
			fixturefiles.AssertUnchanged(t, recoverybinding.RecordPath(f.root), final, winner)
			if winner {
				fixturefiles.AssertUnchanged(t, recoverybinding.ConfigPath(f.root), staged, true)
			} else {
				fixturefiles.AssertUnchanged(t, recoverybinding.ConfigPath(f.root), nil, false)
			}

			if err = replay(); err != nil {
				t.Fatalf("retry after recovery: %v", err)
			}
			got, found, err := recoveryalias.Read(f.root)
			if err != nil || !found || got != f.client.Binding() {
				t.Fatalf("recovery did not retain the original binding: found=%t err=%v", found, err)
			}
			fixturefiles.AssertUnchanged(t, recoverybinding.PendingRecordPath(f.root), nil, false)
			fixturefiles.AssertUnchanged(t, recoverybinding.PendingConfigPath(f.root), nil, false)
		})
	}
}

func TestPrivateRecoveryPublicationProvesConflictBeforeRefusing(t *testing.T) {
	f := newGenerationGuardFixture(t)
	data := fixturefiles.Read(t, f.client.runtimeBinding.ConfigPath)
	record, pending := stagePrivateRecoveryConfig(t, f, data)
	if err := recordfile.Publish(f.base, recoverybinding.PendingRecordPath(f.root), pending); err != nil {
		t.Fatal(err)
	}
	// Different serialized bytes describe the same valid supervisor. Both
	// records decode, but only a durable final pair can prove the conflict.
	winnerData := append([]byte("\n"), data...)
	winner := record
	winner.ConfigSHA256 = taskdigest.ComputeSHA256(winnerData)
	if err := recordfile.Publish(f.base, winner.ConfigPath, winnerData); err != nil {
		t.Fatal(err)
	}
	final, err := controlrecord.MarshalCanonical(winner)
	if err != nil {
		t.Fatal(err)
	}
	unblock := publicationfixture.BlockDirectoryBarrier(t, f.base)
	publicationfixture.AssertUnacknowledged(t, "link conflicting binding", recordfile.Publish(f.base, recoverybinding.RecordPath(f.root), final))
	if got, found, readErr := recoveryconfig.ReadBinding(f.root); readErr != nil || !found || got != winner {
		t.Fatalf("conflicting binding not visible: found=%t err=%v", found, readErr)
	}
	replay := func() error {
		return WithBootstrapLockContext(t.Context(), f.root, func(ctx context.Context) error {
			return f.client.PersistPrivateRecoveryBindingContext(ctx, f.root)
		})
	}
	err = replay()
	unblock()
	if !errors.Is(err, prooferr.ErrUncertainDurability) || !errors.Is(err, os.ErrPermission) || errors.Is(err, protocol.ErrBinding) {
		t.Errorf("relied on an unacknowledged binding conflict: %v", err)
	}
	if err = replay(); !errors.Is(err, protocol.ErrBinding) || errors.Is(err, prooferr.ErrUncertainDurability) {
		t.Fatalf("durable conflict on retry: %v", err)
	}
	fixturefiles.AssertUnchanged(t, recoverybinding.PendingRecordPath(f.root), pending, true)
	fixturefiles.AssertUnchanged(t, recoverybinding.PendingConfigPath(f.root), data, true)
	fixturefiles.AssertUnchanged(t, recoverybinding.RecordPath(f.root), final, true)
	fixturefiles.AssertUnchanged(t, winner.ConfigPath, winnerData, true)
}

func stagePrivateRecoveryConfig(t *testing.T, f generationGuardFixture, data []byte) (recoverybinding.Record, []byte) {
	t.Helper()
	record := recoverybinding.Record{
		SchemaVersion: task.SchemaVersion,
		Supervisor:    f.client.Binding(),
		ConfigPath:    recoverybinding.ConfigPath(f.root),
		ConfigSHA256:  taskdigest.ComputeSHA256(data),
	}
	pending, err := controlrecord.MarshalCanonical(recoverybinding.Publication{SchemaVersion: task.SchemaVersion, Binding: record})
	if err != nil {
		t.Fatal(err)
	}
	if err = recordfile.Publish(f.base, recoverybinding.PendingConfigPath(f.root), data); err != nil {
		t.Fatal(err)
	}
	return record, pending
}

func interruptPrivateRecoveryPublication(t *testing.T, f generationGuardFixture, winner bool) func() {
	t.Helper()
	data := fixturefiles.Read(t, f.client.runtimeBinding.ConfigPath)
	record, pending := stagePrivateRecoveryConfig(t, f, data)
	path := recoverybinding.PendingRecordPath(f.root)
	if winner {
		if err := recordfile.Publish(f.base, path, pending); err != nil {
			t.Fatal(err)
		}
		if err := recordfile.Publish(f.base, record.ConfigPath, data); err != nil {
			t.Fatal(err)
		}
		path = recoverybinding.RecordPath(f.root)
		var err error
		pending, err = controlrecord.MarshalCanonical(record)
		if err != nil {
			t.Fatal(err)
		}
	}
	unblock := publicationfixture.BlockDirectoryBarrier(t, f.base)
	publicationfixture.AssertUnacknowledged(t, "link legacy recovery", recordfile.Publish(f.base, path, pending))
	return unblock
}

func TestPrivateRecoveryPublicationProvesOrphanCleanupBeforeReuse(t *testing.T) {
	f := newGenerationGuardFixture(t)
	stage := recoverybinding.PendingConfigPath(f.root)
	if err := recordfile.Publish(f.base, stage, []byte("orphaned config")); err != nil {
		t.Fatal(err)
	}
	persist := func() error {
		return WithBootstrapLockContext(t.Context(), f.root, func(ctx context.Context) error {
			return f.client.PersistPrivateRecoveryBindingContext(ctx, f.root)
		})
	}
	unblock := publicationfixture.BlockDirectoryBarrier(t, f.base)
	err := persist()
	unblock()
	publicationfixture.AssertUnacknowledged(t, "remove orphaned config", err)
	if _, err = os.Stat(stage); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("stage reused before its removal was durable: %v", err)
	}
	if err = persist(); err != nil {
		t.Fatalf("publish after orphan cleanup: %v", err)
	}
}

func TestPrivateRecoveryPublicationRejectsInvalidStagedConfigBeforePublication(t *testing.T) {
	f := newGenerationGuardFixture(t)
	data := []byte("not: [yaml")
	record, pending := stagePrivateRecoveryConfig(t, f, data)
	if err := recordfile.Publish(f.base, recoverybinding.PendingRecordPath(f.root), pending); err != nil {
		t.Fatal(err)
	}
	persist := func() error {
		return WithBootstrapLockContext(t.Context(), f.root, func(ctx context.Context) error {
			return f.client.PersistPrivateRecoveryBindingContext(ctx, f.root)
		})
	}
	for range 2 {
		if err := persist(); !errors.Is(err, protocol.ErrConfiguration) {
			t.Fatalf("invalid staged config: %v", err)
		}
		fixturefiles.AssertUnchanged(t, record.ConfigPath, nil, false)
		fixturefiles.AssertUnchanged(t, recoverybinding.RecordPath(f.root), nil, false)
		fixturefiles.AssertUnchanged(t, recoverybinding.PendingRecordPath(f.root), pending, true)
		fixturefiles.AssertUnchanged(t, recoverybinding.PendingConfigPath(f.root), data, true)
	}
	// Simulate repair of the corrupt stage. No final file should block
	// publication of the original supervisor's valid config.
	if err := WithBootstrapLock(t.Context(), f.root, func() error { return removePrivateRecoveryStage(f.root) }); err != nil {
		t.Fatal(err)
	}
	if err := persist(); err != nil {
		t.Fatalf("publish after repair: %v", err)
	}
}

// A pending identity publication whose body cannot be proven durable is a
// storage fault a retry repeats. Every published-pair recovery owner returns
// it in its own class, never as a migration requirement or a recovery
// refusal, and replays the publication once the proof recovers.
func TestPublishedPairRecoveryKeepsAFailedPublicationProofUncertain(t *testing.T) {
	entries := map[string]func(context.Context, string) error{
		"observe": func(ctx context.Context, root string) error {
			_, err := ObservePublishedPrivatePairWithLock(ctx, root, Options{})
			return err
		},
		"prepare": func(ctx context.Context, root string) error {
			client, _, err := PreparePublishedPrivateWithLock(ctx, root, Options{})
			if client != nil {
				return errors.Join(err, client.Close())
			}
			return err
		},
		"reconcile": func(ctx context.Context, root string) error {
			_, err := ReconcilePublishedPrivatePairAttemptWithLock(ctx, root, nil, Options{})
			return err
		},
	}
	for name, entry := range entries {
		t.Run(name, func(t *testing.T) {
			root, bindings := generationfixture.New(t)
			base := filepath.Join(root, privatepath.SupervisorDirectory)
			generationfixture.SeedHistory(t, root, bindings, [][2]string{{"A", "B"}}, "B")
			generationfixture.Block(t, root, bindings, "identity publication")
			bindingPath := identityrecord.BindingPath(root)
			binding := fixturefiles.Read(t, bindingPath)
			unblock := publicationfixture.BlockDirectoryBarrier(t, base)
			err := entry(t.Context(), root)
			unblock()
			var refusal *recoveryfault.PrivateRecoveryError
			if !errors.Is(err, prooferr.ErrUncertainDurability) || errors.Is(err, protocol.ErrPrivateSupervisorMigrationRequired) || errors.As(err, &refusal) {
				t.Fatalf("%s over an unproven publication body = %v; want uncertain durability and no migration requirement", name, err)
			}
			fixturefiles.AssertUnchanged(t, bindingPath, binding, true)
			if _, found, readErr := identityrecord.ReadPublication(root); readErr != nil || !found {
				t.Fatalf("failed proof consumed the pending publication: found=%t err=%v", found, readErr)
			}
			if err = entry(t.Context(), root); errors.Is(err, prooferr.ErrUncertainDurability) {
				t.Fatalf("%s after the proof recovered = %v", name, err)
			}
			if _, found, readErr := identityrecord.ReadPublication(root); readErr != nil || found {
				t.Fatalf("recovered %s did not replay the publication: found=%t err=%v", name, found, readErr)
			}
		})
	}
}
