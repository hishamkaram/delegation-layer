package residentfixture

import (
	"bytes"
	"context"
	"errors"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/lifetime/bootid"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure"
	infralaunch "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/launch"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/ownerstatus"
	infraprotocol "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/protocol"
	ownershutdown "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/shutdown"
	infrastartup "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/startup"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

func publishResourceResidentIntent(ctx context.Context, store *taskdir.Store, intent infrastartup.StartupIntent) error {
	journal, err := store.OpenInfrastructureContext(ctx, true)
	if err != nil {
		return err
	}
	_, putErr := journal.PutContext(ctx, "intent-00000000000000000001.json", intent)
	return errors.Join(putErr, journal.Close())
}

func resourceResidentIntent(t *testing.T, store *taskdir.Store, runner string) infrastartup.StartupIntent {
	t.Helper()
	selected := infralaunch.LaunchContext{Protocol: infraprotocol.RecordProtocolVersion, Root: store.Root, RootID: store.RootID, OS: runtime.GOOS, ControlEnvironment: []string{}, MaintenanceEnvironment: []string{}, SupervisorExecutable: filepath.Join(store.Root, "unused-pueue")}
	contextRef, err := infrastructure.StageLaunchContext(t.Context(), store, selected)
	if err != nil {
		t.Fatal(err)
	}
	pin, err := store.PinRootContext(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	boot, err := bootid.Current()
	if err != nil {
		t.Fatal(err)
	}
	inputs := infrastartup.StartupInputs{Kind: infrastartup.StartupRootOwner, Root: store.Root, RootID: store.RootID, BootID: boot, RootDevice: pin.Device(), RootInode: pin.Inode(), Artifacts: infrastartup.Artifacts{Runner: runner}, Context: contextRef}
	digest, err := inputs.Digest()
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	intent := infrastartup.StartupIntent{Protocol: infraprotocol.RecordProtocolVersion, Sequence: 1, Epoch: strings.Repeat("b", 32), Inputs: inputs, InputsSHA256: digest, AcceptedAt: now.Format(time.RFC3339Nano), Deadline: now.Add(15 * time.Second).Format(time.RFC3339Nano)}
	if err = intent.Validate(); err != nil {
		t.Fatal(err)
	}
	return intent
}

func closeRemoteResourceResident(t *testing.T, ctx context.Context, reader *taskdir.ReadOnlyStore, reference infrastartup.StartupReference, done <-chan error, output *bytes.Buffer) bool {
	t.Helper()
	if _, err := ownershutdown.StopOwnerServingAt(ctx, reader, reference); err != nil {
		t.Errorf("stop owned resident: %v", err)
	}
	select {
	case err := <-done:
		if err != nil {
			t.Errorf("resident completion: %v: %s", err, output.String())
		}
	case <-ctx.Done():
		t.Errorf("resident completion unproven: %v", ctx.Err())
		return false
	}
	closed, err := ownerstatus.WaitOwnerProcessClosed(ctx, reader, reference)
	if err != nil || closed.ProcessClosure != ownerstatus.OwnerProcessClosed {
		t.Errorf("resident closure unproven: %+v %v", closed, err)
		return false
	}
	return true
}
