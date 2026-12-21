package privateadmission

import (
	"errors"
	"fmt"
	"maps"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/pueue"
	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/pueue/restartstate"
	"github.com/hishamkaram/delegation-layer/internal/pueue/restartview"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/internal/controlfixture"
	supervisorroutefixture "github.com/hishamkaram/delegation-layer/internal/supervisor/internal/routefixture"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
)

func TestAdmissionRuntimeRestartCannotGrantBootstrapRecovery(t *testing.T) {
	fixture, _ := supervisorroutefixture.NewWarmContinuationFixture(t)
	client, err := pueue.NewClient(fixture.Target, fixture.Options)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := client.CloseAfterPending(nil); closeErr != nil {
			t.Error(closeErr)
		}
	})
	// Historical journal fixture only: there is no daemon or process behind
	// this recorded identity. The public reader validates the pending fence.
	from := restartstate.RuntimeRestartReference(fmt.Sprintf("v1:%s:1:%s:%s", fixture.Store.RootID, strings.Repeat("1", 32), strings.Repeat("a", 64)))
	type restartFixtureRecord struct {
		From            restartstate.RuntimeRestartReference `json:"from"`
		Binding         supervisorref.SupervisorRef          `json:"binding"`
		Phase           restartstate.RuntimeRestartPhase     `json:"phase"`
		OldPID          int                                  `json:"old_pid"`
		OldProcessStart string                               `json:"old_process_start"`
	}
	controlfixture.WriteContinuationFixtureRecord(t, filepath.Join(fixture.Store.Root, ".supervisor", "bootstrap.pending"), struct {
		SchemaVersion int                  `json:"schema_version"`
		Restart       restartFixtureRecord `json:"runtime_restart"`
	}{SchemaVersion: task.SchemaVersion, Restart: restartFixtureRecord{
		From: from, Binding: fixture.Target, Phase: restartstate.RuntimeRestartRequested, OldPID: 101, OldProcessStart: "recorded-only",
	}})
	if pending, readErr := restartview.Pending(t.Context(), fixture.Store.Root); readErr != nil || !pending {
		t.Fatalf("invalid runtime fixture: pending=%t err=%v", pending, readErr)
	}
	before := controlfixture.ParentMigrationTree(t, fixture.Store.Root)
	for _, endpointProvenLive := range []bool{false, true} {
		err = RejectPrivateAdmissionMigrationWithEndpointProof(t.Context(), fixture.Store, client, true, endpointProvenLive)
		if !errors.Is(err, restartstate.ErrPrivateRuntimeRestartPending) || errors.Is(err, queueprotocol.ErrPrivateSupervisorMigrationRequired) {
			t.Fatalf("pending runtime became bootstrap permission: endpoint_live=%t err=%v", endpointProvenLive, err)
		}
	}
	if !maps.Equal(before, controlfixture.ParentMigrationTree(t, fixture.Store.Root)) {
		t.Fatal("runtime refusal changed retained state")
	}
}
