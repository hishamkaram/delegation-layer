package pueue

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/pueue/supervisorroot"
	"github.com/hishamkaram/delegation-layer/internal/pueue/testsupport"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/rootrecord"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
)

func TestReplaceQueuedRunnerCommandsSerializesOnBootstrapLock(t *testing.T) {
	root := testsupport.CanonicalTemp(t)
	base := filepath.Join(root, ".supervisor")
	if err := os.Mkdir(base, 0o700); err != nil {
		t.Fatal(err)
	}
	runner := filepath.Join(testsupport.CanonicalTemp(t), "delegate-run")
	if err := os.WriteFile(runner, []byte("#!/bin/sh\nexit 0\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	rootID, taskID := strings.Repeat("a", 32), strings.Repeat("b", 32)
	rootRecord, err := controlrecord.MarshalCanonical(rootrecord.RootRecord{SchemaVersion: task.SchemaVersion, RootID: rootID, CreatedAt: "2026-01-01T00:00:00Z"})
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(root, "root.json"), rootRecord, 0o600); err != nil {
		t.Fatal(err)
	}
	configPath := supervisorroot.ConfigPath(root)
	client := &Client{
		binding:        supervisorref.SupervisorRef{ConfigPath: configPath},
		runtimeBinding: supervisorref.SupervisorRef{ConfigPath: configPath},
	}
	replacement := protocol.RunnerCommandReplacement{
		NumericID: 1, RootID: rootID, TaskID: taskID,
		Label: "delegate:" + rootID + ":" + taskID, RootPath: root,
		OldRunner: runner, NewRunner: runner,
	}
	heldLock, err := acquireBootstrapLock(context.Background(), filepath.Join(base, "bootstrap.lock"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := closeBootstrapLock(heldLock); closeErr != nil {
			t.Error(closeErr)
		}
	})
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Millisecond)
	defer cancel()
	err = client.ReplaceQueuedRunnerCommands(ctx, []protocol.RunnerCommandReplacement{replacement})
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("runner repair did not wait within the caller's deadline: %v", err)
	}
}
