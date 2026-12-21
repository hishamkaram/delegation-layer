package peerauth

import (
	"errors"
	"testing"

	infradisposition "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/disposition"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/authfixture"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/ownerframe"
	infraorigin "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/origin"
	infrapreparation "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/preparation"
	infrastartup "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/startup"
)

func TestOwnerWireBindsReplaySelectorAndEstablishmentPurpose(t *testing.T) {
	f := authfixture.New(t)
	request, reply := ownerReplySubjectFixture(f, ownerframe.OwnerEnsureOwn)
	request.InitialResultFor = request.Owner
	reply.InitialResultFor = request.Owner
	if err := Reply(f.Intent, f.Assumption, f.Publication, request, reply); err != nil {
		t.Fatal(err)
	}
	changed := reply
	changed.InitialResultFor = infrastartup.StartupReference{}
	if err := Reply(f.Intent, f.Assumption, f.Publication, request, changed); !errors.Is(err, infraorigin.ErrIdentity) {
		t.Fatalf("reply failed to echo explicit selector: %v", err)
	}
	request, reply = ownerReplySubjectFixture(f, ownerframe.OwnerEnsureOther)
	request.Initial = infrastartup.InitialOperation{Kind: infrastartup.InitialMigrateOwn}
	reply.Initial = request.Initial
	reply.InitialResultFor = reply.Startup
	if err := Reply(f.Intent, f.Assumption, f.Publication, request, reply); err != nil {
		t.Fatalf("establishment-only reply not bound: %v", err)
	}
	changed = reply
	changed.InitialResultFor = request.Owner
	if err := changed.Validate(); !errors.Is(err, infraorigin.ErrIdentity) {
		t.Fatalf("establishment selector accepted A instead of B: %v", err)
	}
	changed = reply
	changed.Initial = infrastartup.InitialOperation{}
	if err := Reply(f.Intent, f.Assumption, f.Publication, request, changed); !errors.Is(err, infraorigin.ErrIdentity) {
		t.Fatalf("establishment purpose not echoed: %v", err)
	}
	changed = reply
	changed.Disposition = infradisposition.Disposition{Kind: infradisposition.DispositionWarmReuse}
	if err := changed.Validate(); !errors.Is(err, infraorigin.ErrIdentity) {
		t.Fatalf("A passed B preparation outcome through establishment: %v", err)
	}
}

func TestOwnerWireRejectsForeignSelectorsFailuresAndReports(t *testing.T) {
	f := authfixture.New(t)
	for _, action := range []ownerframe.OwnerAction{ownerframe.OwnerStatus, ownerframe.OwnerEnsureOther} {
		request, _ := ownerReplySubjectFixture(f, action)
		request.InitialResultFor = request.Owner
		if err := request.Validate(); !errors.Is(err, infraorigin.ErrIdentity) {
			t.Fatalf("%s accepted replay selector: %v", action, err)
		}
	}
	_, reply := ownerReplySubjectFixture(f, ownerframe.OwnerEnsureOwn)
	reply.Code = ownerframe.OwnerFault
	reply.Failure = infrapreparation.PreparationFailure{Causes: infrapreparation.PreparationCauses(1 << 31)}
	if err := reply.Validate(); !errors.Is(err, infraorigin.ErrIdentity) {
		t.Fatalf("unknown failure bits accepted: %v", err)
	}
	_, reply = ownerReplySubjectFixture(f, ownerframe.OwnerStatus)
	reply.Code = ownerframe.OwnerFault
	reply.Failure = infrapreparation.PreparationFailure{IndependentFault: true}
	if err := reply.Validate(); !errors.Is(err, infraorigin.ErrIdentity) {
		t.Fatalf("status transported a preparation failure: %v", err)
	}
	_, reply = ownerReplySubjectFixture(f, ownerframe.OwnerEnsureOwn)
	reply.Report = infrapreparation.ManualMigrationReport{State: infrapreparation.ManualMigrationNotInitialized, Legacy: infrapreparation.ManualMigrationLegacyNotPresent, Active: infrapreparation.ManualMigrationActiveNone}
	if err := reply.Validate(); !errors.Is(err, infraorigin.ErrIdentity) {
		t.Fatalf("Own transported a manual-only report: %v", err)
	}
}
