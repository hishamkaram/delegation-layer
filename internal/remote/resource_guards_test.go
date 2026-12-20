package remote

import (
	"context"
	"errors"
	"io"
	"reflect"
	"testing"
	"time"

	peercheck "github.com/hishamkaram/delegation-layer/internal/remote/capability"
	connretry "github.com/hishamkaram/delegation-layer/internal/remote/connection"
	"github.com/hishamkaram/delegation-layer/internal/remote/intentrecord"
	"github.com/hishamkaram/delegation-layer/internal/remote/internal/testsupport/remotetest"
	"github.com/hishamkaram/delegation-layer/internal/remote/protocol"
	"github.com/hishamkaram/delegation-layer/internal/resourceadmission"
)

func TestOverrideSupportIsCheckedBeforeSendAndReusedAfterPreparation(t *testing.T) {
	ref, _ := testReference(t)
	var operations []protocol.Operation
	policy := resourceadmission.GuardPolicy{DisableCPU: true}
	c := Coordinator{ResourceGuards: policy, Exchange: exchangeFunc(func(_ context.Context, r protocol.Request) (protocol.Response, error) {
		operations = append(operations, r.Operation)
		response := remotetest.ResponseFor(r)
		if r.Operation == protocol.Hello {
			response.Capabilities = []string{peercheck.ResourceGuardCapability}
		}
		if r.Operation == protocol.Admit && (r.ResourceGuards == nil || *r.ResourceGuards != policy) {
			t.Errorf("admission lost requested policy: %+v", r.ResourceGuards)
		}
		return response, nil
	})}
	prepared, err := c.PrepareDispatch(t.Context(), ref)
	if err != nil {
		t.Fatal(err)
	}
	assertNotSent(t, ref)
	if _, err = prepared.Dispatch(t.Context(), ref); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(operations, []protocol.Operation{protocol.Hello, protocol.Admit}) {
		t.Fatalf("capability check duplicated or skipped: %v", operations)
	}
	saved, readErr := ref.Intent(t.Context())
	if readErr != nil || !reflect.DeepEqual(saved, remotetest.BriefIntent()) {
		t.Fatalf("invocation policy changed durable intent/config: %+v %v", saved, readErr)
	}
}

func TestUnsupportedOverrideLeavesReferenceUnsentAndUnrejected(t *testing.T) {
	for _, prepare := range []bool{false, true} {
		t.Run(map[bool]string{false: "direct", true: "prepared"}[prepare], func(t *testing.T) {
			ref, _ := testReference(t)
			calls := 0
			c := Coordinator{ResourceGuards: resourceadmission.GuardPolicy{DisableMemory: true}, Exchange: exchangeFunc(func(_ context.Context, r protocol.Request) (protocol.Response, error) {
				calls++
				if r.Operation != protocol.Hello {
					t.Fatalf("unsupported peer received %s", r.Operation)
				}
				return remotetest.ResponseFor(r), nil
			})}
			var err error
			if prepare {
				_, err = c.PrepareDispatch(t.Context(), ref)
			} else {
				_, err = c.Dispatch(t.Context(), ref)
			}
			if !errors.Is(err, peercheck.ErrResourceGuardUnsupported) || errors.Is(err, protocol.ErrAcceptanceUnknown) {
				t.Fatalf("unsupported error=%v", err)
			}
			assertNotSent(t, ref)
			if calls != 1 {
				t.Fatalf("unexpected retries=%d", calls)
			}
		})
	}
}

func assertNotSent(t *testing.T, ref *Reference) {
	t.Helper()
	read, err := ref.readAdmission(t.Context(), false, true)
	if err != nil || read.sent {
		t.Fatalf("unexpected send marker sent=%t err=%v", read.sent, err)
	}
	if read.rejection != nil {
		t.Fatalf("unexpected rejection: %+v", read.rejection)
	}
}

func TestLostOverrideAcknowledgmentReconcilesWithoutPolicyOrNewHello(t *testing.T) {
	ref, _ := testReference(t)
	var operations []protocol.Operation
	c := Coordinator{ResourceGuards: resourceadmission.GuardPolicy{DisableCPU: true}, Retry: connretry.RetryPolicy{Sleep: func(context.Context, time.Duration) error { return nil }}, Exchange: exchangeFunc(func(_ context.Context, r protocol.Request) (protocol.Response, error) {
		operations = append(operations, r.Operation)
		if r.Operation == protocol.Admit {
			return protocol.Response{}, io.ErrUnexpectedEOF
		}
		if r.Operation == protocol.Reconcile && (r.ResourceGuards != nil || r.BeforeWrite != nil) {
			t.Fatal("reconciliation retained admitting fields")
		}
		response := remotetest.ResponseFor(r)
		response.Capabilities = []string{peercheck.ResourceGuardCapability}
		return response, nil
	})}
	if _, err := c.Dispatch(t.Context(), ref); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(operations, []protocol.Operation{protocol.Hello, protocol.Admit, protocol.Reconcile}) {
		t.Fatalf("operations=%v", operations)
	}
	operations = nil
	prepared, err := c.PrepareDispatch(t.Context(), ref)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = prepared.Dispatch(t.Context(), ref); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(operations, []protocol.Operation{protocol.Reconcile}) {
		t.Fatalf("recorded send renegotiated or replayed: %v", operations)
	}
}

func TestGuardOverrideIsAdmissionOnly(t *testing.T) {
	policy := resourceadmission.GuardPolicy{DisableCPU: true}
	for _, op := range []protocol.Operation{protocol.Hello, protocol.Prepare, protocol.Reconcile, protocol.Status, protocol.Collect, protocol.Cancel, protocol.Events, protocol.Reply, protocol.Steer, protocol.StageBegin, protocol.StageChunk, protocol.StageCommit, protocol.Download} {
		if err := (protocol.Request{Version: protocol.ProtocolVersion, Operation: op, ResourceGuards: &policy}).Validate(); !errors.Is(err, protocol.ErrProtocol) {
			t.Errorf("%s accepted override: %v", op, err)
		}
	}
	if err := (protocol.Request{Version: protocol.ProtocolVersion, Operation: protocol.Admit, ResourceGuards: &policy}).Validate(); err != nil {
		t.Fatal(err)
	}
}

func TestPreparedOverrideCannotBeReusedForAnotherPolicy(t *testing.T) {
	ref, _ := testReference(t)
	hellos := 0
	c := Coordinator{ResourceGuards: resourceadmission.GuardPolicy{DisableCPU: true}, Exchange: exchangeFunc(func(_ context.Context, r protocol.Request) (protocol.Response, error) {
		if r.Operation == protocol.Hello {
			hellos++
		}
		response := remotetest.ResponseFor(r)
		response.Capabilities = []string{peercheck.ResourceGuardCapability}
		return response, nil
	})}
	prepared, err := c.PrepareDispatch(t.Context(), ref)
	if err != nil {
		t.Fatal(err)
	}
	prepared.ResourceGuards = resourceadmission.GuardPolicy{DisableMemory: true}
	if _, err = prepared.Dispatch(t.Context(), ref); err != nil {
		t.Fatal(err)
	}
	if hellos != 2 {
		t.Fatalf("policy reused another capability observation: %d", hellos)
	}
}

func TestChangingGuardsCannotRescueDurablyRejectedReference(t *testing.T) {
	ref, _ := testReference(t)
	digest, err := intentrecord.Digest(remotetest.BriefIntent())
	if err != nil {
		t.Fatal(err)
	}
	rejection := remotetest.ResponseFor(protocol.Request{})
	rejection.TaskRecord = "not_created"
	if err = ref.recordRejection(t.Context(), digest, rejection); err != nil {
		t.Fatal(err)
	}
	c := Coordinator{ResourceGuards: resourceadmission.GuardPolicy{DisableCPU: true}, Exchange: exchangeFunc(func(context.Context, protocol.Request) (protocol.Response, error) {
		t.Fatal("durable rejection contacted peer")
		return protocol.Response{}, nil
	})}
	c, err = c.PrepareDispatch(t.Context(), ref)
	if err != nil {
		t.Fatal(err)
	}
	response, err := c.Dispatch(t.Context(), ref)
	if !errors.Is(err, ErrAdmissionRejected) || response.TaskRecord != "not_created" {
		t.Fatalf("changed guard altered rejection: %+v %v", response, err)
	}
}
