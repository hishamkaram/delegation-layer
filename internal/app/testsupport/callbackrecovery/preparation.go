package callbackrecovery

import (
	"bytes"
	"context"
	"errors"
	"os"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/componentfixture"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/generationguard"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/testfile"
	"github.com/hishamkaram/delegation-layer/internal/pueue"
	"github.com/hishamkaram/delegation-layer/internal/pueue/bindingrecord"
	"github.com/hishamkaram/delegation-layer/internal/pueue/recoveryalias"
	supervisortimeout "github.com/hishamkaram/delegation-layer/internal/supervisor/timeout"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
)

func (replacement Replacement) FailPreparation(t *testing.T, owner *componentfixture.Owner, setup pueue.Options, afterRename bool) {
	t.Helper()
	original := testfile.Read(t, replacement.Predecessor.ConfigPath)
	denied := errors.New("injected callback preparation commit fault")
	options := owner.SetupOptions(setup)
	options.PrivateGenerationGuard = generationguard.Commit(func(ctx context.Context, root string, commit func() error) error {
		alias, present, err := recoveryalias.Read(root)
		if err != nil {
			return err
		}
		if present && supervisorref.SameSupervisorIdentity(alias, replacement.Predecessor) && !afterRename {
			return denied
		}
		if err = owner.GuardPrivateGenerationCommit(ctx, root, commit); err != nil {
			return err
		}
		if afterRename && !bytes.Equal(original, testfile.Read(t, replacement.Predecessor.ConfigPath)) {
			return denied
		}
		return nil
	})
	before := len(owner.DaemonWaits())
	var candidate *pueue.Client
	err := pueue.WithBootstrapLockContext(t.Context(), replacement.Files.Root, func(ctx context.Context) error {
		var prepareErr error
		candidate, prepareErr = pueue.PreparePrivateForMigrationWithLock(ctx, replacement.Client, replacement.Daemon, replacement.Files.Root, options)
		owner.OwnClient(candidate, prepareErr)
		return prepareErr
	})
	owner.OwnDaemonClients(candidate, before)
	if !errors.Is(err, denied) {
		t.Fatalf("fixture did not reach callback commit fault: %v", err)
	}
	replacement.requireFaultState(t, owner, setup, original, afterRename)
}

func (replacement Replacement) requireFaultState(t *testing.T, owner *componentfixture.Owner, setup pueue.Options, original []byte, afterRename bool) {
	t.Helper()
	published, found, err := bindingrecord.Read(replacement.Files.Root)
	if err != nil || !found || published != replacement.Predecessor {
		t.Fatalf("preparation fault changed canonical A: found=%t err=%v", found, err)
	}
	alias, found, err := recoveryalias.Read(replacement.Files.Root)
	if err != nil || !found || !supervisorref.SameSupervisorIdentity(alias, replacement.Predecessor) {
		t.Fatalf("preparation fault lost exact predecessor alias: found=%t err=%v", found, err)
	}
	changed := !bytes.Equal(original, testfile.Read(t, replacement.Predecessor.ConfigPath))
	if changed != afterRename {
		t.Fatalf("callback fault wrong rename phase: changed=%t want=%t", changed, afterRename)
	}
	if starts := string(testfile.Read(t, replacement.Files.Starts)); starts != "A\nB\n" || len(owner.DaemonWaits()) != 2 {
		t.Fatalf("preparation fault did not own one temporary A Start: %q", starts)
	}
	ctx, cancel := supervisortimeout.ControlContextWithParent(t.Context(), setup)
	defer cancel()
	if err = componentfixture.Await(ctx, owner.DaemonWaits()); err != nil {
		t.Fatal(err)
	}
	if _, err = os.Stat(replacement.Files.Ready); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("safe preparation fault retained a ready predecessor: %v", err)
	}
	RequireNoIntent(t, replacement.Files.Root)
}

func RequireRetainedConfig(t *testing.T, path string, before os.FileInfo, contents []byte) {
	t.Helper()
	after, err := os.Stat(path)
	if err != nil || !os.SameFile(before, after) || !bytes.Equal(contents, testfile.Read(t, path)) {
		t.Fatalf("post-rename retry rewrote already-selected callback config: %v", err)
	}
}
