package connectorrequest_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/app"
	"github.com/hishamkaram/delegation-layer/internal/testutil/hanglimit"

	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/connectorfixture"

	"github.com/hishamkaram/delegation-layer/internal/app/connectorfailure"

	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/lifetimelease"

	"github.com/hishamkaram/delegation-layer/internal/taskdir/faultfixture"

	cleanupfixture "github.com/hishamkaram/delegation-layer/internal/app/workspaceuse/testsupport"

	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

type connectorInventoryDirectoryGate struct {
	faultfixture.BaseFaultInjector
	directory string
	entered   chan struct{}
	release   chan struct{}
	once      sync.Once
}

func (g *connectorInventoryDirectoryGate) OnDirBarrier(path string) error {
	if path == g.directory {
		g.once.Do(func() { close(g.entered) })
		<-g.release
	}
	return nil
}

func startConnectorInventoryDirectoryCreation(t *testing.T, f *connectorfixture.State) func() {
	t.Helper()
	_, meta, err := f.Task.PreparedRecords()
	if err != nil {
		t.Fatal(err)
	}
	request := *f.Request
	request.TaskID = strings.Repeat("e", 32)
	request.Origin, request.ConnectorContext = nil, nil
	proposed := *meta
	proposed.TaskID = request.TaskID
	gate := &connectorInventoryDirectoryGate{directory: filepath.Join(f.Store.Root, "tasks", request.TaskID), entered: make(chan struct{}), release: make(chan struct{})}
	f.Store.SetFaultInjector(gate)
	done := make(chan error, 1)
	var once sync.Once
	join := func() {
		once.Do(func() {
			close(gate.release)
			if createErr := <-done; createErr != nil {
				t.Error("inventory fixture creator:", createErr)
			}
		})
	}
	t.Cleanup(join)
	go func() {
		directory, createErr := f.Store.CreateTaskContext(t.Context(), request.TaskID, &request, []byte("brief"), &proposed)
		if directory != nil {
			createErr = errors.Join(createErr, directory.Close())
		}
		done <- createErr
	}()
	select {
	case <-gate.entered:
	case <-time.After(hanglimit.Duration):
		t.Fatal("creator did not publish the paused directory")
	}
	return join
}

func TestConnectorPublicInventoryRetriesVisibleTaskPreparation(t *testing.T) {
	f := connectorfixture.Open(t)
	join := startConnectorInventoryDirectoryCreation(t, f)
	defer join()
	var stdout, stderr bytes.Buffer
	code := app.Run([]string{"origin", "inventory", "--gateway-id", "gateway", "--generation", "generation", "--expected-root", f.RootToken, "--root", f.Store.Root, "--json"}, &stdout, &stderr, connectorDependencies())
	var response controlresponse.Envelope
	if err := json.Unmarshal(stdout.Bytes(), &response); err != nil {
		t.Fatalf("inventory response exit=%d output=%q diagnostics=%q: %v", code, stdout.String(), stderr.String(), err)
	}
	if code != 3 {
		t.Errorf("active ordinary creator inventory exit=%d, want retryable exit3: %+v", code, response)
	}
	if response.Connector != nil && response.Connector.Inventory != nil {
		t.Errorf("active ordinary creator published inventory proof: %+v", response.Connector.Inventory)
	}
}

func TestConnectorBusyLifetimeCleanupIsFatalNotPending(t *testing.T) {
	f := connectorfixture.Open(t)
	lease := lifetimelease.Acquire(t, f.Store)
	f.Store.SetFaultInjector(&cleanupfixture.JoinedCleanupFault{Name: ".lifetime-owner.lock", Cause: task.ErrLockBusy})
	cause := lease.ReleaseWithError(nil)
	if cause == nil || !lease.CleanupPending() {
		t.Fatal("fixture did not retain lifetime cleanup")
	}
	result, code, causeErr := connectorfailure.Result(controlresponse.New("resolve"), cause)
	if code != 1 || !errors.Is(causeErr, task.ErrLockBusy) {
		t.Fatalf("active cleanup became retryable pending: %+v", result)
	}
	f.Store.SetFaultInjector(nil)
	if err := lease.Release(); err != nil {
		t.Fatal(err)
	}
	if taskdir.CleanupHasRetainedStore(cause) {
		t.Fatal("settled historical cleanup still owns dependency")
	}
	historical, historyCode, historyErr := connectorfailure.Result(controlresponse.New("resolve"), cause)
	if historyCode != 1 || !errors.Is(historyErr, cause) {
		t.Fatalf("historical cleanup fault became pending: %+v", historical)
	}
}

func TestConnectorInventoryBusyCleanupIsFatalNotPending(t *testing.T) {
	f := connectorfixture.Open(t)
	reader, err := taskdir.OpenStore(f.Store.Root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := reader.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	joinCreator := startConnectorInventoryDirectoryCreation(t, f)
	defer joinCreator()
	reader.SetFaultInjector(&cleanupfixture.JoinedCleanupFault{Name: ".maintenance.lock", Cause: task.ErrLockBusy})
	inventory, cause := reader.OriginInventoryContext(t.Context(), "gateway", "generation", "", 10, f.RootToken)
	var retained *taskdir.ConnectorMaintenanceCleanupError
	errors.As(cause, &retained)
	t.Cleanup(func() {
		reader.SetFaultInjector(nil)
		if retained != nil {
			if releaseErr := retained.Release(); releaseErr != nil {
				t.Error(releaseErr)
			}
		}
	})
	if retained == nil || !errors.Is(cause, task.ErrLockBusy) || inventory.Complete || inventory.CompletenessReceipt != "" || len(inventory.Entries) != 0 {
		t.Fatalf("fixture lost busy cleanup or yielded completeness: %+v %v", inventory, cause)
	}
	result, code, causeErr := connectorfailure.Result(controlresponse.New("origin"), cause)
	if code != 1 || !errors.Is(causeErr, cause) {
		t.Fatalf("inventory cleanup fault became retryable busy: %+v", result)
	}
	reader.SetFaultInjector(nil)
	if err = retained.Release(); err != nil {
		t.Fatal(err)
	}
	if historical, historyCode, historyErr := connectorfailure.Result(controlresponse.New("origin"), cause); historyCode != 1 || !errors.Is(historyErr, cause) {
		t.Fatalf("historical inventory cleanup fault became pending: %+v", historical)
	}
}
