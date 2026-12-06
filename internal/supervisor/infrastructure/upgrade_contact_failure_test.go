package infrastructure

import (
	"bufio"
	"context"
	"errors"
	"io"
	"net"
	"os"
	"slices"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/task"
)

func TestUpgradeClientFailureErrorPreservesGraphAndIndependentCleanup(t *testing.T) {
	primary := errors.Join(context.DeadlineExceeded, errors.New("/private/socket primary"))
	cleanup := errors.New("/private/path cleanup")
	original := ownerUpgradeReply{Protocol: ownerUpgradeProtocolVersion}
	for _, verified := range []bool{false, true} {
		reply, err := finishUpgradeContact(original, UpgradeClientMutation, UpgradeClientReplyRead, true, verified, primary, cleanup)
		if !errors.Is(err, context.DeadlineExceeded) || !errors.Is(err, cleanup) {
			t.Fatal("lost original causes")
		}
		if (reply == original) != verified {
			t.Fatal("verified reply retention changed")
		}
		entries := upgradeClientFailuresForTest(err)
		if len(entries) != 2 || entries[0].Step != UpgradeClientReplyRead || entries[1].Step != UpgradeClientCleanup {
			t.Fatalf("independent edges lost: %+v", entries)
		}
		if entries[0].OutcomeUnknown == verified || entries[1].OutcomeUnknown == verified {
			t.Fatal("incorrect mutation uncertainty")
		}
		if entries[0].CauseCategory() != "deadline" || entries[1].CauseCategory() != "operational" {
			t.Fatal("cleanup inherited primary cause")
		}
		if strings.Contains(err.Error(), "private") {
			t.Fatal("raw error leaked")
		}
	}
}

func upgradeClientFailuresForTest(err error) []*UpgradeClientFailureError {
	var result []*UpgradeClientFailureError
	task.AnyErrorNode(err, func(node error) bool {
		var failure *UpgradeClientFailureError
		if errors.As(node, &failure) && failure != nil && !slices.Contains(result, failure) {
			result = append(result, failure)
		}
		return false
	})
	return result
}

func TestUpgradeClientFailureErrorClassifiesTypedCauses(t *testing.T) {
	for _, tc := range []struct {
		cause error
		want  string
	}{{context.Canceled, "canceled"}, {context.DeadlineExceeded, "deadline"}, {ErrIdentity, "identity"}, {ErrOwnerIncompatible, "protocol"}, {io.EOF, "transport"}, {io.ErrShortWrite, "transport"}, {&net.OpError{Op: "dial", Net: "unix", Err: syscall.ECONNREFUSED}, "transport"}, {&os.PathError{Op: "lstat", Path: "/private/missing", Err: syscall.ENOENT}, "operational"}, {errors.New("deadline exceeded /private/path"), "operational"}} {
		err := WrapUpgradeClientFailure(UpgradeClientPrepare, UpgradeClientOwnerProbe, false, tc.cause)
		var failure *UpgradeClientFailureError
		if !errors.As(err, &failure) || failure.CauseCategory() != tc.want || !errors.Is(err, tc.cause) {
			t.Fatalf("classification: %s %v", tc.want, err)
		}
		if !errors.Is(WrapUpgradeClientFailure(UpgradeClientPrepare, UpgradeClientEstablishment, false, err), err) {
			t.Fatal("outer wrapper degraded edge")
		}
	}
}

func TestUpgradeClientReplyLossAndValidationNeverReplay(t *testing.T) {
	for _, variant := range []string{"handshake_loss", "mutation_loss", "malformed", "mismatched"} {
		t.Run(variant, func(t *testing.T) { exerciseUpgradeClientReplyFailure(t, variant) })
	}
}

func exerciseUpgradeClientReplyFailure(t *testing.T, variant string) {
	t.Helper()
	f := newOwnerContactFixture(t)
	var mutations atomic.Int32
	f.beginAccept(t)
	done := make(chan error, 1)
	go func() { done <- serveUpgradeClientReplyFailure(f, variant, &mutations) }()
	t.Cleanup(func() {
		if err := <-done; err != nil {
			t.Error(err)
		}
	})
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	outcome, err := RequestBoundUpgrade(ctx, f.reader, f.auth.request.Owner, UpgradeRequest{Action: UpgradeEnsure})
	if err == nil || outcome != (UpgradeOutcome{}) {
		t.Fatalf("unverified owner data accepted: %+v %v", outcome, err)
	}
	failures := upgradeClientFailuresForTest(err)
	if len(failures) != 1 {
		t.Fatalf("want one edge: %+v", failures)
	}
	wantPhase, wantUnknown, wantCalls := UpgradeClientMutation, true, int32(1)
	if variant == "handshake_loss" {
		wantPhase, wantUnknown, wantCalls = UpgradeClientHandshake, false, 0
	}
	if failures[0].Phase != wantPhase || failures[0].OutcomeUnknown != wantUnknown || mutations.Load() != wantCalls {
		t.Fatalf("incorrect edge/replay: %+v writes=%d", failures[0], mutations.Load())
	}
	wantStep := UpgradeClientReplyRead
	if variant == "malformed" || variant == "mismatched" {
		wantStep = UpgradeClientReplyValidation
	}
	if failures[0].Step != wantStep {
		t.Fatalf("wrong local step: %+v", failures[0])
	}
	requireNoOwnerContactConnection(t, f.auth.listener)
}

// The creator joins this finite server before fixture/store cleanup.
func serveUpgradeClientReplyFailure(f ownerContactFixture, variant string, mutations *atomic.Int32) error {
	exchanges := 1
	if variant != "handshake_loss" {
		exchanges = 2
	}
	for i := 0; i < exchanges; i++ {
		conn, err := f.auth.listener.AcceptUnix()
		if err != nil {
			return err
		}
		err = replyUpgradeClientFailure(conn, variant, i, mutations)
		if err = errors.Join(err, conn.Close()); err != nil {
			return err
		}
	}
	return nil
}

func replyUpgradeClientFailure(conn *net.UnixConn, variant string, index int, mutations *atomic.Int32) error {
	if err := conn.SetDeadline(time.Now().Add(5 * time.Second)); err != nil {
		return err
	}
	request, err := readOwnerFrame[ownerUpgradeRequest](bufio.NewReader(conn))
	if err != nil {
		return err
	}
	if request.Request.Action != UpgradeStatus {
		mutations.Add(1)
	}
	if index == 0 && variant != "handshake_loss" {
		return writeOwnerFrame(conn, upgradeReply(request, UpgradeOutcome{Condition: UpgradeOK, Preflight: UpgradePreflight{State: UpgradePreflightPassed}}))
	}
	switch variant {
	case "malformed":
		_, err = io.WriteString(conn, "{malformed}\n")
		return err
	case "mismatched":
		request.Request.Action = UpgradeStatus
		return writeOwnerFrame(conn, upgradeReply(request, UpgradeOutcome{Condition: UpgradeOK, Preflight: UpgradePreflight{State: UpgradePreflightPassed}}))
	default:
		return nil
	}
}

type upgradePartialWriter struct {
	receipt []byte
	cause   error
}

func (w *upgradePartialWriter) Write(data []byte) (int, error) {
	w.receipt = append(w.receipt, data[0])
	return 1, w.cause
}

func TestUpgradeClientPartialWriteRetainsUnknownOutcome(t *testing.T) {
	f := newOwnerContactFixture(t)
	legacy := f.auth.request
	request := ownerUpgradeRequest{Protocol: ownerUpgradeProtocolVersion, RootID: legacy.RootID, Owner: legacy.Owner, PublicationSHA256: legacy.PublicationSHA256, Client: legacy.Client, Deadline: legacy.Deadline, Request: UpgradeRequest{Action: UpgradeEnsure, Context: f.auth.intent.Inputs.Context}}
	writeFault := errors.New("private partial transport fault")
	receiver := &upgradePartialWriter{cause: writeFault}
	writer := upgradeContactWriter{writer: receiver}
	err := writeOwnerFrame(&writer, request)
	if !writer.attempted || len(receiver.receipt) != 1 || !errors.Is(err, writeFault) {
		t.Fatalf("partial write not exercised: %v", err)
	}
	reply, err := finishUpgradeContact(ownerUpgradeReply{}, UpgradeClientMutation, UpgradeClientRequestWrite, writer.attempted, false, err, nil)
	entries := upgradeClientFailuresForTest(err)
	if reply != (ownerUpgradeReply{}) || len(entries) != 1 || !entries[0].OutcomeUnknown || entries[0].Step != UpgradeClientRequestWrite || !errors.Is(err, writeFault) {
		t.Fatalf("partial write lost uncertainty: %v", err)
	}
	// Invalid requests fail before the transport is entered.
	writer = upgradeContactWriter{writer: receiver}
	request.Protocol = 0
	if err = writeOwnerFrame(&writer, request); err == nil || writer.attempted || len(receiver.receipt) != 1 {
		t.Fatal("pre-write validation claimed a write")
	}
}

func TestUpgradeClientBeforeWriteKeepsContextCauses(t *testing.T) {
	for _, deadline := range []bool{false, true} {
		t.Run(map[bool]string{false: "canceled", true: "deadline"}[deadline], func(t *testing.T) {
			f := newOwnerContactFixture(t)
			legacy := f.auth.request
			request := ownerUpgradeRequest{Protocol: ownerUpgradeProtocolVersion, RootID: legacy.RootID, Owner: legacy.Owner, PublicationSHA256: legacy.PublicationSHA256, Client: legacy.Client, Deadline: legacy.Deadline, Request: UpgradeRequest{Action: UpgradeEnsure, Context: f.auth.intent.Inputs.Context}}
			ctx, cancel := context.WithCancel(t.Context())
			cancel()
			want := context.Canceled
			if deadline {
				ctx, cancel = context.WithDeadline(t.Context(), time.Unix(1, 0))
				defer cancel()
				want = context.DeadlineExceeded
			}
			reply, err := contactUpgradeOwner(ctx, f.reader, f.journal.pin, request, UpgradeClientMutation)
			entries := upgradeClientFailuresForTest(err)
			if !errors.Is(err, want) || reply != (ownerUpgradeReply{}) || len(entries) != 1 {
				t.Fatalf("lost context cause: %v", err)
			}
			if entries[0].OutcomeUnknown || entries[0].Step != UpgradeClientRecords {
				t.Fatalf("prewrite failure became uncertain: %+v", entries[0])
			}
			requireNoOwnerContactConnection(t, f.auth.listener)
		})
	}
}

func TestUpgradeClientIdentityFailureIsLocalBeforeDial(t *testing.T) {
	f := newOwnerContactFixture(t)
	legacy := f.auth.request
	request := ownerUpgradeRequest{Protocol: ownerUpgradeProtocolVersion, RootID: legacy.RootID, Owner: legacy.Owner, PublicationSHA256: legacy.PublicationSHA256, Client: legacy.Client, Deadline: legacy.Deadline, Request: UpgradeRequest{Action: UpgradeEnsure, Context: f.auth.intent.Inputs.Context}}
	request.Client = differentOwnerFixtureProcess(t, request.Client)
	if err := request.validate(); err != nil {
		t.Fatalf("identity counterexample is not a valid request: %v", err)
	}
	reply, err := contactUpgradeOwner(t.Context(), f.reader, f.journal.pin, request, UpgradeClientMutation)
	entries := upgradeClientFailuresForTest(err)
	if reply != (ownerUpgradeReply{}) || !errors.Is(err, ErrIdentity) || len(entries) != 1 {
		t.Fatalf("local identity failure lost cause or accepted reply: %v", err)
	}
	if entries[0].Phase != UpgradeClientMutation || entries[0].Step != UpgradeClientIdentity || entries[0].CauseCategory() != "identity" || entries[0].OutcomeUnknown {
		t.Fatalf("local identity failure misattributed: %+v", entries[0])
	}
	if strings.Contains(err.Error(), request.Client.StartToken) || strings.Contains(err.Error(), f.journal.pin.Root()) {
		t.Fatalf("local identity error leaked private subject: %v", err)
	}
	requireNoOwnerContactConnection(t, f.auth.listener)
}
