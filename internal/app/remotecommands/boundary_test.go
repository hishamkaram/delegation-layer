package remotecommands

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/app/remotecommands/testsupport/pinnedstores"
	"github.com/hishamkaram/delegation-layer/internal/app/remotecommands/testsupport/referencefixture"
	"github.com/hishamkaram/delegation-layer/internal/remote"
	connretry "github.com/hishamkaram/delegation-layer/internal/remote/connection"
	remoteprotocol "github.com/hishamkaram/delegation-layer/internal/remote/protocol"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	lifecyclefixture "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/testsupport"
	"github.com/hishamkaram/delegation-layer/internal/testutil/hanglimit"
)

func TestRemoteBindingFailuresKeepAbsenceMismatchAndUnreadableEvidenceDistinct(t *testing.T) {
	store, dir, record := lifecyclefixture.NewAppTestTask(t, false)
	identity := remoteprotocol.Identity{Host: "worker.example", Port: 22, User: "runner", HostKey: "SHA256:fixture", Root: store.Root, RootID: store.RootID}
	request := remoteprotocol.Request{
		Version: remoteprotocol.ProtocolVersion, Operation: remoteprotocol.Status, Expected: &identity,
		Root: store.Root, TaskID: record.TaskID, IntentSHA256: taskdigest.ComputeSHA256([]byte("other intent")),
	}
	client := Client{Stores: pinnedstores.Access{}}
	check := func(code string) {
		t.Helper()
		response := client.Execute(t.Context(), request)
		if err := response.Validate(); err != nil || response.Failure == nil || response.Failure.Code != code || response.TaskRecord != "" || response.Existing || len(response.Envelope) != 0 {
			t.Fatalf("request binding = %+v, %v; want %s without task outcome", response.Failure, err, code)
		}
		if strings.Contains(response.Failure.Message, "private-fixture") || strings.Contains(response.Failure.Message, store.Root) {
			t.Fatal("binding failure disclosed stored request data or path")
		}
	}
	check("identity_mismatch") // Local request, no remote binding.
	path := filepath.Join(dir.Dir, "task.json")
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	check("acceptance_unknown")
	if err := os.WriteFile(path, []byte(`{"private-fixture":true}`), 0o600); err != nil {
		t.Fatal(err)
	}
	check("evidence_unavailable")
}

// A sender decides from these names what this release can read. The answer names
// them even where no supervisor runs, as here.
func TestHelloNamesEveryInteractionCapability(t *testing.T) {
	store, _, _ := lifecyclefixture.NewAppTestTask(t, false)
	response := (Client{Stores: pinnedstores.Access{}}).Execute(t.Context(), remoteprotocol.Request{Version: remoteprotocol.ProtocolVersion, Operation: remoteprotocol.Hello, Root: store.Root})
	for _, name := range []string{"interaction-version-2", "interaction-version-3"} {
		if !slices.Contains(response.Capabilities, name) {
			t.Errorf("hello lacks %s: %v", name, response.Capabilities)
		}
	}
}

type payloadReadExchange struct {
	data             []byte
	descriptor       remoteprotocol.Descriptor
	calls            int
	changeDescriptor bool
}

type stalledPayloadExchange struct {
	release <-chan struct{}
	entered chan<- time.Time
}

func (e stalledPayloadExchange) Call(ctx context.Context, _ remoteprotocol.Request) (remoteprotocol.Response, error) {
	deadline, _ := ctx.Deadline()
	e.entered <- deadline
	select {
	case <-ctx.Done():
		return remoteprotocol.Response{}, ctx.Err()
	case <-e.release:
		return remoteprotocol.Response{}, context.Canceled
	}
}

func TestPayloadStreamPreservesCallerBoundAndCancelsStalledExchange(t *testing.T) {
	reference, _ := referencefixture.New(t)
	intent, err := reference.Intent(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(10 * time.Second)
	caller, stopCaller := context.WithDeadline(t.Context(), deadline)
	defer stopCaller()
	ctx, cancel := context.WithTimeout(caller, remote.DefaultTransferTimeout)
	defer cancel()
	release, done := make(chan struct{}), make(chan struct{})
	entered := make(chan time.Time, 1)
	t.Cleanup(func() {
		close(release)
		<-done
	})
	reader := &payloadReader{
		ctx: ctx, coordinator: remote.Coordinator{Exchange: stalledPayloadExchange{release: release, entered: entered}},
		request: remoteprotocol.Request{
			Version: remoteprotocol.ProtocolVersion, Operation: remoteprotocol.Download, Expected: &intent.Destination,
			Root: intent.Destination.Root, TaskID: intent.TaskID, IntentSHA256: taskdigest.ComputeSHA256([]byte("intent")),
			Transfer: &remoteprotocol.TransferRequest{Selector: "payload"},
		},
		descriptor: remoteprotocol.Descriptor{Name: "result.txt", Length: 1, SHA256: taskdigest.ComputeSHA256([]byte("x"))},
	}
	result := make(chan error, 1)
	go func() {
		defer close(done)
		var buffer [1]byte
		_, readErr := reader.Read(buffer[:])
		result <- readErr
	}()
	select {
	case got := <-entered:
		if !got.Equal(deadline) {
			t.Fatalf("transfer replaced caller deadline: got=%s want=%s", got, deadline)
		}
	case <-time.After(hanglimit.Duration):
		t.Fatal("payload reader never entered the controlled stalled exchange")
	}
	stopCaller()
	select {
	case err := <-result:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("stalled transfer lost caller cancellation: %v", err)
		}
	case <-time.After(hanglimit.Duration):
		t.Fatal("stalled transfer retained its reader after caller cancellation")
	}
}

func (e *payloadReadExchange) Call(_ context.Context, request remoteprotocol.Request) (remoteprotocol.Response, error) {
	e.calls++
	start, length := request.Transfer.Offset, request.Transfer.Length
	descriptor := e.descriptor
	if e.changeDescriptor {
		descriptor.SHA256 = taskdigest.ComputeSHA256([]byte("changed"))
	}
	return remoteprotocol.Response{Version: remoteprotocol.ProtocolVersion, Identity: *request.Expected, Data: append([]byte(nil), e.data[start:start+length]...), Transfer: &remoteprotocol.TransferReceipt{Availability: "available", Descriptor: descriptor, Length: length, Offset: start + length, Complete: start+length == int64(len(e.data))}}, nil
}

func TestPayloadReaderUsesBoundedExistingDownloadAndRejectsDescriptorDrift(t *testing.T) {
	reference, _ := referencefixture.New(t)
	intent, err := reference.Intent(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	data := bytes.Repeat([]byte("z"), remoteprotocol.MaxDataBytes+3)
	descriptor := remoteprotocol.Descriptor{Name: "result.txt", Length: int64(len(data)), SHA256: taskdigest.ComputeSHA256(data)}
	exchange := &payloadReadExchange{data: data, descriptor: descriptor}
	request := remoteprotocol.Request{Version: remoteprotocol.ProtocolVersion, Operation: remoteprotocol.Download, Expected: &intent.Destination, Root: intent.Destination.Root, TaskID: intent.TaskID, IntentSHA256: taskdigest.ComputeSHA256([]byte("intent")), Transfer: &remoteprotocol.TransferRequest{Selector: "payload"}}
	reader := &payloadReader{ctx: t.Context(), coordinator: remote.Coordinator{Exchange: exchange}, request: request, descriptor: descriptor}
	buffer := make([]byte, len(data))
	n, err := reader.Read(buffer)
	if err != nil || n != remoteprotocol.MaxDataBytes {
		t.Fatalf("first bounded read=%d, %v", n, err)
	}
	if n, err = reader.Read(buffer); err != nil || n != 3 {
		t.Fatalf("remaining read=%d, %v", n, err)
	}
	if n, err = reader.Read(buffer); n != 0 || !errors.Is(err, io.EOF) || exchange.calls != 2 {
		t.Fatalf("end=%d,%v calls=%d", n, err, exchange.calls)
	}
	exchange.changeDescriptor = true
	reader.offset = 0
	if n, err = reader.Read(buffer); n != 0 || !errors.Is(err, remoteprotocol.ErrProtocol) {
		t.Fatalf("descriptor drift accepted=%d,%v", n, err)
	}
}

func TestRemoteFinalPinFailureKeepsAdmissionUnknown(t *testing.T) {
	for _, operation := range []remoteprotocol.Operation{remoteprotocol.Admit, remoteprotocol.Reconcile} {
		for _, record := range []string{"created", "not_created"} {
			response := remoteprotocol.Response{Version: remoteprotocol.ProtocolVersion, Identity: remoteprotocol.Identity{Root: "/recorded-root"}, TaskRecord: record, Existing: true, Envelope: []byte(`{"task_record":"created"}`)}
			result := remoteFinalPinFailure(operation, response, remoteprotocol.ErrIdentity)
			if result.TaskRecord != "unknown" || result.Failure == nil || result.Failure.Code != "acceptance_unknown" || result.Existing || len(result.Envelope) != 0 {
				t.Fatalf("root change became definite failure: %+v", result)
			}
			err := &connretry.OperationError{Code: result.Failure.Code, Message: result.Failure.Message}
			if !errors.Is(err, remoteprotocol.ErrAcceptanceUnknown) {
				t.Fatalf("uncertainty classification lost: %v", err)
			}
		}
	}
}
