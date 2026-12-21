package peerauth

import (
	"context"
	"errors"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	infradisposition "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/disposition"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/authfixture"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/ownerframe"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/ownerwire"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/startupfixture"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/wirefixture"
	infralaunch "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/launch"
	infraorigin "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/origin"
	infrapreparation "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/preparation"
	infraprotocol "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/protocol"
	infrarestart "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/restart"
	infrastartup "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/startup"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/recordid"
)

func TestOwnerAuthenticationAcceptsActualPeerAfterStartupDeadline(t *testing.T) {
	fixture := authfixture.New(t)
	expired, err := fixture.Intent.Expired(time.Now())
	if err != nil || !expired {
		t.Fatalf("fixture must be historical startup: %v", err)
	}
	if err = Request(t.Context(), fixture.Server, fixture.Intent, fixture.Assumption, fixture.Publication, fixture.Request); err != nil {
		t.Fatal(err)
	}
	if err = Peer(t.Context(), fixture.Client, fixture.Intent, fixture.Assumption, fixture.Publication); err != nil {
		t.Fatal(err)
	}
}

func TestOwnerAuthenticationRefusesEnsureOtherForSameOwner(t *testing.T) {
	fixture := authfixture.New(t)
	request := fixture.Request
	request.Action = ownerframe.OwnerEnsureOther
	request.Context = infralaunch.LaunchContextReference{SHA256: strings.Repeat("d", 64)}
	request.Target = infraorigin.Record{Root: filepath.Join(fixture.Root, "other"), RootID: strings.Repeat("e", 32)}
	if err := Request(t.Context(), fixture.Server, fixture.Intent, fixture.Assumption, fixture.Publication, request); err != nil {
		t.Fatalf("valid other-root request failed native authentication: %v", err)
	}
	request.Target = infraorigin.Record{Root: fixture.Root, RootID: fixture.Intent.Inputs.RootID}
	if err := Request(t.Context(), fixture.Server, fixture.Intent, fixture.Assumption, fixture.Publication, request); !errors.Is(err, infraorigin.ErrIdentity) {
		t.Fatalf("authenticated owner accepted its own root as EnsureOther: %v", err)
	}
}

func TestOwnerAuthenticationRefusesChangedClientAndSubject(t *testing.T) {
	fixture := authfixture.New(t)
	for _, kind := range []string{"pid", "token", "epoch", "namespace", "publication", "reference", "action", "target"} {
		changed := fixture.Request
		switch kind {
		case "pid":
			changed.Client.PID++
		case "token":
			changed.Client = startupfixture.DifferentProcess(t, changed.Client)
		case "epoch":
			changed.Owner.Epoch = strings.Repeat("e", 32)
		case "namespace":
			changed.RootID = strings.Repeat("e", 32)
		case "publication":
			changed.PublicationSHA256 = strings.Repeat("e", 64)
		case "reference":
			changed.Owner.IntentSHA256 = strings.Repeat("e", 64)
		case "action":
			changed.Action = "unsupported"
		case "target":
			changed.Target = infraorigin.Record{Root: "/wrong", RootID: strings.Repeat("e", 32)}
		}
		requireOwnerAuthRefusal(t, Request(t.Context(), fixture.Server, fixture.Intent, fixture.Assumption, fixture.Publication, changed))
	}
}

func requireOwnerAuthRefusal(t *testing.T, err error) {
	t.Helper()
	if err == nil || errors.Is(err, task.ErrEvidenceFault) {
		t.Fatalf("authentication accepted/used evidence classification: %v", err)
	}
}

func TestOwnerAuthenticationRefusesChangedOwnerRecords(t *testing.T) {
	fixture := authfixture.New(t)
	for _, kind := range []string{"pid", "token", "uid", "assumption-digest", "endpoint"} {
		assumption, publication, request := changedOwnerAuthenticationRecords(t, fixture, kind)
		requireOwnerAuthRefusal(t, Peer(t.Context(), fixture.Client, fixture.Intent, assumption, publication))
		requireOwnerAuthRefusal(t, Request(t.Context(), fixture.Server, fixture.Intent, assumption, publication, request))
	}
}

func changedOwnerAuthenticationRecords(t *testing.T, fixture *authfixture.Fixture, kind string) (infrastartup.StartupAssumption, infrastartup.OwnerPublication, ownerframe.OwnerRequest) {
	t.Helper()
	assumption, publication, request := fixture.Assumption, fixture.Publication, fixture.Request
	switch kind {
	case "pid":
		assumption.Process.PID++
	case "token":
		assumption.Process = startupfixture.DifferentProcess(t, assumption.Process)
	case "uid":
		assumption.UID++
	case "assumption-digest":
		publication.AssumptionSHA256 = strings.Repeat("e", 64)
	case "endpoint":
		publication.Endpoint.Path = filepath.Join(fixture.Root, "wrong")
	}
	if kind == "pid" || kind == "token" || kind == "uid" {
		digest, err := assumption.Digest(fixture.Intent)
		if err != nil {
			t.Fatal(err)
		}
		publication.AssumptionSHA256 = digest
		digest, err = publication.Digest(fixture.Intent, assumption)
		if err != nil {
			t.Fatal(err)
		}
		request.PublicationSHA256 = digest
	}
	return assumption, publication, request
}

func TestOwnerAuthenticationBootPrecedesKernelPeerObservation(t *testing.T) {
	fixture := authfixture.New(t)
	fixture.Intent.Inputs.BootID = startupfixture.OtherStableBoot(t, fixture.Intent.Inputs.BootID)
	fixture.Rebind(t)
	if err := fixture.Client.Close(); err != nil {
		t.Fatal(err)
	}
	if err := fixture.Server.Close(); err != nil {
		t.Fatal(err)
	}
	for _, err := range []error{
		Peer(t.Context(), fixture.Client, fixture.Intent, fixture.Assumption, fixture.Publication),
		Request(t.Context(), fixture.Server, fixture.Intent, fixture.Assumption, fixture.Publication, fixture.Request),
	} {
		if !errors.Is(err, infraorigin.ErrIdentity) || errors.Is(err, net.ErrClosed) {
			t.Fatalf("historical boot reached native peer PID query: %v", err)
		}
	}
}

func TestOwnerAuthenticationPreservesContextAndNativeErrors(t *testing.T) {
	fixture := authfixture.New(t)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := Request(ctx, fixture.Server, fixture.Intent, fixture.Assumption, fixture.Publication, fixture.Request); !errors.Is(err, context.Canceled) || errors.Is(err, task.ErrEvidenceFault) {
		t.Fatalf("canceled authentication: %v", err)
	}
	if err := Peer(ctx, fixture.Client, fixture.Intent, fixture.Assumption, fixture.Publication); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled peer authentication: %v", err)
	}
	var absent context.Context
	if err := Peer(absent, fixture.Client, fixture.Intent, fixture.Assumption, fixture.Publication); !errors.Is(err, os.ErrInvalid) {
		t.Fatalf("nil context: %v", err)
	}
	if err := Peer(t.Context(), nil, fixture.Intent, fixture.Assumption, fixture.Publication); !errors.Is(err, os.ErrInvalid) {
		t.Fatalf("nil peer: %v", err)
	}
	if err := fixture.Client.Close(); err != nil {
		t.Fatal(err)
	}
	if err := Peer(t.Context(), fixture.Client, fixture.Intent, fixture.Assumption, fixture.Publication); !errors.Is(err, net.ErrClosed) {
		t.Fatalf("native close cause lost: %v", err)
	}
}

func TestOwnerReplyBindingKeepsExactActionAndTargetSubject(t *testing.T) {
	fixture := authfixture.New(t)
	for _, action := range []ownerframe.OwnerAction{ownerframe.OwnerStatus, ownerframe.OwnerEnsureOwn, ownerframe.OwnerEnsureOther, ownerframe.OwnerRecoverSaved, ownerframe.OwnerPrepareContinuation} {
		request, reply := ownerReplySubjectFixture(fixture, action)
		if err := Reply(fixture.Intent, fixture.Assumption, fixture.Publication, request, reply); err != nil {
			t.Fatalf("valid %s binding: %v", action, err)
		}
		for _, kind := range []string{"root-id", "reference", "publication", "action", "target"} {
			changed := reply
			switch kind {
			case "root-id":
				changed.RootID = strings.Repeat("e", 32)
			case "reference":
				changed.OwnerRef.IntentSHA256 = strings.Repeat("e", 64)
			case "publication":
				changed.PublicationSHA256 = strings.Repeat("e", 64)
			case "action":
				changed.Action = ownerframe.OwnerEnsureOther
				changed.Target = infraorigin.Record{Root: filepath.Join(fixture.Root, "other"), RootID: strings.Repeat("e", 32)}
				changed.Startup = infrastartup.StartupReference{Sequence: 2, Epoch: strings.Repeat("d", 32), IntentSHA256: strings.Repeat("d", 64)}
				if action == ownerframe.OwnerEnsureOther {
					changed.Action = ownerframe.OwnerStatus
					changed.Target = infraorigin.Record{}
					changed.Startup = infrastartup.StartupReference{}
				}
			case "target":
				changed.Target.Root = filepath.Join(fixture.Root, "different-target")
			}
			requireOwnerAuthRefusal(t, Reply(fixture.Intent, fixture.Assumption, fixture.Publication, request, changed))
		}
	}
}

func ownerReplySubjectFixture(fixture *authfixture.Fixture, action ownerframe.OwnerAction) (ownerframe.OwnerRequest, ownerframe.OwnerReply) {
	request := fixture.Request
	request.Action = action
	reply := ownerframe.OwnerReply{Protocol: ownerwire.Protocol, RootID: request.RootID, OwnerRef: request.Owner, PublicationSHA256: request.PublicationSHA256, Action: action, Code: ownerframe.OwnerOK}
	switch action {
	case ownerframe.OwnerStatus:
	case ownerframe.OwnerRuntimeRestartPreflight:
		request.Context = fixture.Intent.Inputs.Context
		reply.Context = request.Context
		reply.RestartPreflight = infrarestart.RuntimeRestartPreflight{Protocol: infraprotocol.RuntimeRestartProtocolVersion, From: infrarestart.RuntimeRestartReference{RootID: request.RootID, Startup: request.Owner}, Custody: infrarestart.RuntimeRestartCustodyUnknown, ObservedAt: "2026-11-12T00:00:00Z"}
	case ownerframe.OwnerRuntimeRestart:
		request.RestartFrom, reply.RestartFrom = request.Owner, request.Owner
		reply.Target = infraorigin.Record{Root: fixture.Root, RootID: request.RootID}
		reply.Startup = request.Owner
		reply.RuntimeRestart = infrarestart.RuntimeRestartReport{From: request.Owner, Phase: infrarestart.RuntimeRestartDaemonClosed}
	case ownerframe.OwnerRecoverSaved, ownerframe.OwnerPrepareContinuation:
		selected := wirefixture.PreparationSubject(action)
		request.Source, request.Context = selected.Source, selected.Context
		request.Source.RootID = request.RootID
		reply.Source, reply.Context = request.Source, request.Context
		reply.Target = infraorigin.Record{Root: fixture.Root, RootID: request.RootID}
		reply.Startup = request.Owner
		reply.Disposition = infradisposition.Disposition{Kind: infradisposition.DispositionWarmReuse}
	case ownerframe.OwnerEnsureOwn, ownerframe.OwnerMigrateOwn:
		if action == ownerframe.OwnerMigrateOwn {
			reply.Report = infrapreparation.ManualMigrationReport{State: infrapreparation.ManualMigrationNotInitialized, Legacy: infrapreparation.ManualMigrationLegacyNotPresent, Active: infrapreparation.ManualMigrationActiveNone}
		} else {
			reply.Disposition = infradisposition.Disposition{Kind: infradisposition.DispositionWarmReuse}
		}
		reply.Target = infraorigin.Record{Root: fixture.Root, RootID: fixture.Intent.Inputs.RootID}
		reply.Startup = request.Owner
	case ownerframe.OwnerEnsureOther:
		request.Target = infraorigin.Record{Root: filepath.Join(fixture.Root, "target"), RootID: strings.Repeat("e", 32)}
		request.Context = infralaunch.LaunchContextReference{SHA256: strings.Repeat("d", 64)}

		reply.Context = request.Context
		// Establishment returns B's startup only; preparation is a direct B RPC.
		reply.Target = request.Target
		reply.Startup = infrastartup.StartupReference{Sequence: 2, Epoch: strings.Repeat("d", 32), IntentSHA256: strings.Repeat("d", 64)}
	}
	return request, reply
}

func TestOwnerReplyBindingPermitsCanonicalOwnRefusalButNotWrongRoot(t *testing.T) {
	fixture := authfixture.New(t)
	request, reply := ownerReplySubjectFixture(fixture, ownerframe.OwnerEnsureOwn)
	reply.Code = ownerframe.OwnerRefused
	reply.Target, reply.Startup = infraorigin.Record{}, infrastartup.StartupReference{}
	if err := Reply(fixture.Intent, fixture.Assumption, fixture.Publication, request, reply); err != nil {
		t.Fatalf("canonical own refusal: %v", err)
	}
	reply.Target = infraorigin.Record{Root: filepath.Join(fixture.Root, "different"), RootID: fixture.Intent.Inputs.RootID}
	if err := reply.Validate(); err != nil {
		t.Fatalf("wrong-root fixture must be independently shape valid: %v", err)
	}
	requireOwnerAuthRefusal(t, Reply(fixture.Intent, fixture.Assumption, fixture.Publication, request, reply))
}

func TestOwnerAuthenticationShapePrecedesBootAndRedactsDomainErrors(t *testing.T) {
	fixture := authfixture.New(t)
	fixture.Intent.Inputs.BootID = startupfixture.OtherStableBoot(t, fixture.Intent.Inputs.BootID)
	fixture.Rebind(t)
	request := fixture.Request
	request.RootID = "sensitive-root-value"
	if err := fixture.Server.Close(); err != nil {
		t.Fatal(err)
	}
	err := Request(t.Context(), fixture.Server, fixture.Intent, fixture.Assumption, fixture.Publication, request)
	if !errors.Is(err, recordid.ErrInvalidRootID) || errors.Is(err, net.ErrClosed) || errors.Is(err, task.ErrEvidenceFault) || strings.Contains(err.Error(), "sensitive") {
		t.Fatalf("shape cause lost/rendered or native query ran first: %v", err)
	}
	reply := ownerframe.OwnerReply{Protocol: ownerwire.Protocol, RootID: request.RootID, OwnerRef: request.Owner, PublicationSHA256: request.PublicationSHA256, Action: ownerframe.OwnerStatus, Code: ownerframe.OwnerOK}
	err = Reply(fixture.Intent, fixture.Assumption, fixture.Publication, request, reply)
	if !errors.Is(err, recordid.ErrInvalidRootID) || strings.Contains(err.Error(), "sensitive") {
		t.Fatalf("reply binding rendered domain input: %v", err)
	}
}

func TestOwnerAuthenticationDeadlineAndClosedRequestErrorsStayClassifiable(t *testing.T) {
	fixture := authfixture.New(t)
	ctx, cancel := context.WithDeadline(t.Context(), time.Now().Add(-time.Second))
	defer cancel()
	for _, err := range []error{
		Request(ctx, fixture.Server, fixture.Intent, fixture.Assumption, fixture.Publication, fixture.Request),
		Peer(ctx, fixture.Client, fixture.Intent, fixture.Assumption, fixture.Publication),
	} {
		if !errors.Is(err, context.DeadlineExceeded) || errors.Is(err, task.ErrEvidenceFault) {
			t.Fatalf("deadline cause lost: %v", err)
		}
	}
	if err := fixture.Server.Close(); err != nil {
		t.Fatal(err)
	}
	err := Request(t.Context(), fixture.Server, fixture.Intent, fixture.Assumption, fixture.Publication, fixture.Request)
	if !errors.Is(err, net.ErrClosed) || errors.Is(err, task.ErrEvidenceFault) {
		t.Fatalf("closed request peer cause lost: %v", err)
	}
}
