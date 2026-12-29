package infrastructure

import (
	"bufio"
	"context"
	"errors"
	"io"
	"net"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	infraclient "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/client"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/exchange"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/exchangefixture"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/ownerframe"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/ownerrpc"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/ownerwire"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/startupfixture"
	infraorigin "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/origin"
	infraupgrade "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/upgrade"
	"github.com/hishamkaram/delegation-layer/internal/testutil/hanglimit"
)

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
	ctx, cancel := context.WithTimeout(t.Context(), hanglimit.Duration)
	defer cancel()
	outcome, err := infraclient.RequestBoundUpgrade(ctx, f.reader, f.auth.Request.Owner, infraupgrade.UpgradeRequest{Action: infraupgrade.UpgradeEnsure})
	if err == nil || outcome != (infraupgrade.UpgradeOutcome{}) {
		t.Fatalf("unverified owner data accepted: %+v %v", outcome, err)
	}
	failures := exchangefixture.UpgradeFailures(err)
	if len(failures) != 1 {
		t.Fatalf("want one edge: %+v", failures)
	}
	wantPhase, wantUnknown, wantCalls := infraupgrade.UpgradeClientMutation, true, int32(1)
	if variant == "handshake_loss" {
		wantPhase, wantUnknown, wantCalls = infraupgrade.UpgradeClientHandshake, false, 0
	}
	if failures[0].Phase != wantPhase || failures[0].OutcomeUnknown != wantUnknown || mutations.Load() != wantCalls {
		t.Fatalf("incorrect edge/replay: %+v writes=%d", failures[0], mutations.Load())
	}
	wantStep := infraupgrade.UpgradeClientReplyRead
	if variant == "malformed" || variant == "mismatched" {
		wantStep = infraupgrade.UpgradeClientReplyValidation
	}
	if failures[0].Step != wantStep {
		t.Fatalf("wrong local step: %+v", failures[0])
	}
	requireNoOwnerContactConnection(t, f.auth.Listener)
}

// The creator joins this finite server before fixture/store cleanup.
func serveUpgradeClientReplyFailure(f ownerContactFixture, variant string, mutations *atomic.Int32) error {
	exchanges := 1
	if variant != "handshake_loss" {
		exchanges = 2
	}
	for i := 0; i < exchanges; i++ {
		conn, err := f.auth.Listener.AcceptUnix()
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
	if err := conn.SetDeadline(time.Now().Add(hanglimit.Duration)); err != nil {
		return err
	}
	request, err := ownerframe.ReadOwnerFrame[ownerframe.OwnerUpgradeRequest](bufio.NewReader(conn))
	if err != nil {
		return err
	}
	if request.Request.Action != infraupgrade.UpgradeStatus {
		mutations.Add(1)
	}
	if index == 0 && variant != "handshake_loss" {
		return ownerframe.WriteOwnerFrame(conn, ownerframe.UpgradeReply(request, infraupgrade.UpgradeOutcome{Condition: infraupgrade.UpgradeOK, Preflight: infraupgrade.UpgradePreflight{State: infraupgrade.UpgradePreflightPassed}}))
	}
	switch variant {
	case "malformed":
		_, err = io.WriteString(conn, "{malformed}\n")
		return err
	case "mismatched":
		request.Request.Action = infraupgrade.UpgradeStatus
		return ownerframe.WriteOwnerFrame(conn, ownerframe.UpgradeReply(request, infraupgrade.UpgradeOutcome{Condition: infraupgrade.UpgradeOK, Preflight: infraupgrade.UpgradePreflight{State: infraupgrade.UpgradePreflightPassed}}))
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
	legacy := f.auth.Request
	request := ownerframe.OwnerUpgradeRequest{Protocol: ownerwire.UpgradeProtocol, RootID: legacy.RootID, Owner: legacy.Owner, PublicationSHA256: legacy.PublicationSHA256, Client: legacy.Client, Deadline: legacy.Deadline, Request: infraupgrade.UpgradeRequest{Action: infraupgrade.UpgradeEnsure, Context: f.auth.Intent.Inputs.Context}}
	writeFault := errors.New("private partial transport fault")
	receiver := &upgradePartialWriter{cause: writeFault}
	wrote, err := ownerrpc.WriteUpgrade(receiver, request)
	if !wrote || len(receiver.receipt) != 1 || !errors.Is(err, writeFault) {
		t.Fatalf("partial write not exercised: %v", err)
	}
	reply, err := exchange.CompleteUpgrade(ownerframe.OwnerUpgradeReply{}, infraupgrade.UpgradeClientMutation, infraupgrade.UpgradeClientRequestWrite, wrote, false, err, nil)
	entries := exchangefixture.UpgradeFailures(err)
	if reply != (ownerframe.OwnerUpgradeReply{}) || len(entries) != 1 || !entries[0].OutcomeUnknown || entries[0].Step != infraupgrade.UpgradeClientRequestWrite || !errors.Is(err, writeFault) {
		t.Fatalf("partial write lost uncertainty: %v", err)
	}
	// Invalid requests fail before the transport is entered.
	request.Protocol = 0
	if wrote, err = ownerrpc.WriteUpgrade(receiver, request); err == nil || wrote || len(receiver.receipt) != 1 {
		t.Fatal("pre-write validation claimed a write")
	}
}

func TestUpgradeClientBeforeWriteKeepsContextCauses(t *testing.T) {
	for _, deadline := range []bool{false, true} {
		t.Run(map[bool]string{false: "canceled", true: "deadline"}[deadline], func(t *testing.T) {
			f := newOwnerContactFixture(t)
			legacy := f.auth.Request
			request := ownerframe.OwnerUpgradeRequest{Protocol: ownerwire.UpgradeProtocol, RootID: legacy.RootID, Owner: legacy.Owner, PublicationSHA256: legacy.PublicationSHA256, Client: legacy.Client, Deadline: legacy.Deadline, Request: infraupgrade.UpgradeRequest{Action: infraupgrade.UpgradeEnsure, Context: f.auth.Intent.Inputs.Context}}
			ctx, cancel := context.WithCancel(t.Context())
			cancel()
			want := context.Canceled
			if deadline {
				ctx, cancel = context.WithDeadline(t.Context(), time.Unix(1, 0))
				defer cancel()
				want = context.DeadlineExceeded
			}
			reply, err := ownerrpc.Upgrade(ctx, f.reader, f.journal.pin, request, infraupgrade.UpgradeClientMutation)
			entries := exchangefixture.UpgradeFailures(err)
			if !errors.Is(err, want) || reply != (ownerframe.OwnerUpgradeReply{}) || len(entries) != 1 {
				t.Fatalf("lost context cause: %v", err)
			}
			if entries[0].OutcomeUnknown || entries[0].Step != infraupgrade.UpgradeClientRecords {
				t.Fatalf("prewrite failure became uncertain: %+v", entries[0])
			}
			requireNoOwnerContactConnection(t, f.auth.Listener)
		})
	}
}

func TestUpgradeClientIdentityFailureIsLocalBeforeDial(t *testing.T) {
	f := newOwnerContactFixture(t)
	legacy := f.auth.Request
	request := ownerframe.OwnerUpgradeRequest{Protocol: ownerwire.UpgradeProtocol, RootID: legacy.RootID, Owner: legacy.Owner, PublicationSHA256: legacy.PublicationSHA256, Client: legacy.Client, Deadline: legacy.Deadline, Request: infraupgrade.UpgradeRequest{Action: infraupgrade.UpgradeEnsure, Context: f.auth.Intent.Inputs.Context}}
	request.Client = startupfixture.DifferentProcess(t, request.Client)
	if err := request.Validate(); err != nil {
		t.Fatalf("identity counterexample is not a valid request: %v", err)
	}
	reply, err := ownerrpc.Upgrade(t.Context(), f.reader, f.journal.pin, request, infraupgrade.UpgradeClientMutation)
	entries := exchangefixture.UpgradeFailures(err)
	if reply != (ownerframe.OwnerUpgradeReply{}) || !errors.Is(err, infraorigin.ErrIdentity) || len(entries) != 1 {
		t.Fatalf("local identity failure lost cause or accepted reply: %v", err)
	}
	if entries[0].Phase != infraupgrade.UpgradeClientMutation || entries[0].Step != infraupgrade.UpgradeClientIdentity || entries[0].CauseCategory() != "identity" || entries[0].OutcomeUnknown {
		t.Fatalf("local identity failure misattributed: %+v", entries[0])
	}
	if strings.Contains(err.Error(), request.Client.StartToken) || strings.Contains(err.Error(), f.journal.pin.Root()) {
		t.Fatalf("local identity error leaked private subject: %v", err)
	}
	requireNoOwnerContactConnection(t, f.auth.Listener)
}
