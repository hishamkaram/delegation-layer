package nativecli

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"

	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	processidentity "github.com/hishamkaram/delegation-layer/internal/lifetime/process"
	infraclient "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/client"
	infraorigin "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/origin"
	infraprotocol "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/protocol"
	infrarestart "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/restart"
	infrastartup "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/startup"
	"github.com/hishamkaram/delegation-layer/internal/testutil/causeassert"

	"github.com/hishamkaram/delegation-layer/internal/app/runtimerestart"

	"github.com/hishamkaram/delegation-layer/internal/predicate"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/ownerstatus"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/testutil/hanglimit"
)

func BookkeepingSurvivesFailedPreflight(t *testing.T, store *taskdir.Store) {
	ctx, cancel := context.WithTimeout(t.Context(), hanglimit.Duration)
	defer cancel()
	reader, err := taskdir.OpenReadOnlyStoreContext(ctx, store.Root, predicate.Default())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := reader.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	expected, err := infraclient.ProbeOwner(ctx, reader)
	if err != nil {
		t.Fatal(err)
	}
	// This existing component host refuses custody preflight. Its canonical
	// native owner and saved subject remain available for independent cleanup.
	if _, err = infraclient.ReadRuntimeRestartPreflight(ctx, reader, infrastartup.StartupReference{}); !errors.Is(err, infraprotocol.ErrOwnerRequest) {
		t.Fatalf("fixture did not refuse preflight: %v", err)
	}
	cleanup := &Fixture{root: store.Root, rootID: store.RootID}
	cleanup.pinRoot(t)
	t.Cleanup(func() {
		if closeErr := cleanup.closePins(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	if err = cleanup.ensureCleanupStartup(ctx, reader); err != nil {
		t.Fatalf("failed custody preflight prevented canonical cleanup bookkeeping: %v", err)
	}
	if !slices.Equal(cleanup.startups, []infrastartup.StartupReference{expected}) {
		t.Fatal("cleanup did not retain the exact authenticated original owner")
	}
	selected, err := ownerstatus.ObserveOwnerProcessClosed(ctx, reader, expected)
	if err != nil || cleanup.verifyOriginalOwner(selected) != nil {
		t.Fatal("cleanup lost the exact original native owner process")
	}
	for _, rootID := range []string{"", "foreign-root"} {
		unowned := &Fixture{root: store.Root, rootID: rootID}
		err = unowned.ensureCleanupStartup(ctx, reader)
		causeassert.Require(t, "missing or foreign root", err, infraorigin.ErrIdentity)
		if len(unowned.startups) != 0 || unowned.originalOwner != (processidentity.ProcessRef{}) {
			t.Fatal("cleanup adopted a missing or foreign root identity")
		}
	}
	response := controlresponse.Envelope{Error: "private diagnostic", SupervisorControl: &controlresponse.SupervisorControl{
		RuntimeRestart: &runtimerestart.Response{Custody: infrarestart.RuntimeRestartCustodyUnknown, FromStartup: "private startup token"},
	}}
	facts := cleanup.preflightFailureFacts(ctx, response, errors.New("private error /secret/environment"))
	assertRuntimeRestartCLICleanupFailureFacts(t, facts)
}

func assertRuntimeRestartCLICleanupFailureFacts(t *testing.T, facts runtimeRestartCLIPreflightFacts) {
	t.Helper()
	if facts.PublicCause != "unclassified" || facts.Custody != "unknown" || facts.OwnerProbe != "ok" || !facts.KnownOwnerMatches || facts.Target != "absent" {
		t.Fatalf("failure facts lost their allowlisted native boundary: %+v", facts)
	}
	for _, secret := range []string{"private", "secret"} {
		if strings.Contains(fmt.Sprint(facts), secret) {
			t.Fatal("failure facts exposed a raw diagnostic or startup token")
		}
	}
}

func RefusesUnpublishedOwner(t *testing.T, store *taskdir.Store) {
	ctx, cancel := context.WithTimeout(t.Context(), hanglimit.Duration)
	defer cancel()
	reader, err := taskdir.OpenReadOnlyStoreContext(ctx, store.Root, predicate.Default())
	if err != nil {
		t.Fatal(err)
	}
	cleanup := &Fixture{root: store.Root, rootID: store.RootID}
	err = cleanup.ensureCleanupStartup(ctx, reader)
	closeErr := reader.Close()
	if err == nil || closeErr != nil || len(cleanup.startups) != 0 || cleanup.originalOwner != (processidentity.ProcessRef{}) {
		t.Fatal("cleanup adopted a root without a canonical native startup")
	}
}

func RefreshesNonemptyHistory(t *testing.T, store *taskdir.Store) {
	ctx, cancel := context.WithTimeout(t.Context(), hanglimit.Duration)
	defer cancel()
	reader, err := taskdir.OpenReadOnlyStoreContext(ctx, store.Root, predicate.Default())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := reader.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	expected, err := infraclient.ProbeOwner(ctx, reader)
	if err != nil {
		t.Fatal(err)
	}
	cleanup := &Fixture{root: store.Root, rootID: store.RootID, startups: []infrastartup.StartupReference{expected}}
	cleanup.pinRoot(t)
	t.Cleanup(func() {
		if closeErr := cleanup.closePins(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	if err = cleanup.ensureCleanupStartup(ctx, reader); err != nil || cleanup.cleanupOwner != expected || cleanup.cleanupProcess == (processidentity.ProcessRef{}) {
		t.Fatalf("known history prevented a fresh current-owner identity observation: %v", err)
	}
}

func RetainsOpenTasksAndExactOwner(t *testing.T, store *taskdir.Store) {
	ctx, cancel := context.WithTimeout(t.Context(), hanglimit.Duration)
	defer cancel()
	reader, err := taskdir.OpenReadOnlyStoreContext(ctx, store.Root, predicate.Default())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := reader.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	expected, err := infraclient.ObserveOwnerProcess(ctx, reader)
	if err != nil {
		t.Fatal(err)
	}
	openTasks := errors.New("owned task scope remains open")
	cleanup := &Fixture{root: store.Root, rootID: store.RootID, started: true, closeTasks: func(context.Context) error { return openTasks }}
	cleanup.pinRoot(t)
	cleanupErr := cleanup.cleanup(ctx)
	if !errors.Is(cleanupErr, openTasks) || cleanup.cleanupProcess.PID() != expected.PID || cleanup.cleanupProcess.StartToken() != expected.StartToken {
		t.Fatalf("open task cleanup lost the exact retained owner: %v", cleanupErr)
	}
	if !strings.Contains(cleanupErr.Error(), fmt.Sprintf("pid=%d", expected.PID)) || !strings.Contains(cleanupErr.Error(), expected.StartToken) {
		t.Fatal("retained cleanup did not report its native owner identity")
	}
	if _, err = os.Stat(store.Root); err != nil {
		t.Fatalf("open task cleanup removed the owned root: %v", err)
	}
	if current, probeErr := infraclient.ObserveOwnerProcess(ctx, reader); probeErr != nil || current != expected {
		t.Fatalf("open task cleanup stopped or replaced its owner: %+v %v", current, probeErr)
	}
}
