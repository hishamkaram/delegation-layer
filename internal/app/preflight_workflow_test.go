package app

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/preflightcase"

	admissionrequest "github.com/hishamkaram/delegation-layer/internal/admission/request"
	admissionstatic "github.com/hishamkaram/delegation-layer/internal/admission/static"
	"github.com/hishamkaram/delegation-layer/internal/app/commandinput"
	providercandidate "github.com/hishamkaram/delegation-layer/internal/provider/candidate"
	providercontract "github.com/hishamkaram/delegation-layer/internal/provider/contract"
	"github.com/hishamkaram/delegation-layer/internal/testutil/resourcecheck"

	capabilityview "github.com/hishamkaram/delegation-layer/internal/app/capability"

	"github.com/hishamkaram/delegation-layer/internal/config"
	taskrequest "github.com/hishamkaram/delegation-layer/internal/task/request"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
)

func TestPreflightWorkflowKeepsStaticEvidenceAndNeverCreatesAuthority(t *testing.T) {
	for _, test := range []struct {
		name, provider, model             string
		prepareFault, finalizeFault       error
		status, reason                    string
		code, prepareCalls, finalizeCalls int
	}{
		{name: "ready", status: capabilityview.PreflightReady, reason: "static_admission_ready", prepareCalls: 1, finalizeCalls: 1},
		{name: "blocked candidate", prepareFault: providercontract.ErrAuthenticationBlocked, status: capabilityview.PreflightBlocked, reason: "static_admission_rejected", code: 2, prepareCalls: 1},
		{name: "blocked finalizer", finalizeFault: providercontract.ErrAuthenticationBlocked, status: capabilityview.PreflightBlocked, reason: "static_admission_rejected", code: 2, prepareCalls: 1, finalizeCalls: 1},
		{name: "unsupported finalizer", finalizeFault: errors.New("fixture unavailable"), status: capabilityview.PreflightUnsupported, reason: "static_admission_rejected", code: 2, prepareCalls: 1, finalizeCalls: 1},
		{name: "unknown provider", provider: "missing:provider", code: 2},
		{name: "unsupported option", model: "unsupported", code: 2},
	} {
		t.Run(test.name, func(t *testing.T) {
			fixture := preflightcase.Fixture{Root: filepath.Join(t.TempDir(), "state"), Cwd: t.TempDir(), PrepareFault: test.prepareFault, FinalizeFault: test.finalizeFault}
			catalog := preflightcase.Catalog(t, fixture.Candidate)
			id := test.provider
			if id == "" {
				id = "fixture:preflight"
			}
			result := preflight(Arguments{Values: commandinput.Values{Root: fixture.Root, Cwd: fixture.Cwd, Provider: id, Config: taskrequest.TaskConfig{Permission: config.ModeReadOnly, Budget: "1m", Model: test.model}}}, Dependencies{ResourceChecker: resourcecheck.Clear(), Catalog: catalog})
			if result.code != test.code || result.response.Status != test.status || fixture.Prepared() != test.prepareCalls || fixture.Finalized() != test.finalizeCalls {
				t.Fatalf("static preflight order/result changed: %+v, calls=%d/%d", result, fixture.Prepared(), fixture.Finalized())
			}
			checkPreflightCapability(t, result.response.Capability, test.status, test.reason)
			if test.status == capabilityview.PreflightReady && result.response.Capability.ProviderExecutable != "/fixture/provider" {
				t.Fatalf("preflight lost resolved provider path: %+v", result.response.Capability)
			}
			if _, err := os.Lstat(fixture.Root); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("preflight created durable state/supervisor authority: %v", err)
			}
		})
	}
}

func checkPreflightCapability(t *testing.T, report *capabilityview.Report, status, reason string) {
	t.Helper()

	if reason == "" {
		if report != nil {
			t.Fatal("capability published before catalog request validation")
		}
	} else {
		if report == nil || report.Verification != "preflight" || report.ReasonCode != reason {
			t.Fatalf("wrong static capability: %+v", report)
		}
		wantAuthentication, wantAcceptance := capabilityview.AuthenticationUnknown, capabilityview.AcceptanceNotRun
		if status == capabilityview.PreflightBlocked {
			wantAuthentication, wantAcceptance = capabilityview.AuthenticationBlocked, capabilityview.AcceptanceBlocked
		}
		if report.LiveAcceptance.Status != wantAcceptance || report.LiveAcceptance.Authentication != wantAuthentication {
			t.Fatalf("static preflight invented live proof: %+v", report.LiveAcceptance)
		}
	}
}

func TestPreflightPlacementRejectionRetainsOwnerIdentity(t *testing.T) {
	root, cwd := filepath.Join(t.TempDir(), "state"), t.TempDir()
	fixture := preflightcase.Fixture{Cwd: cwd}
	catalog := preflightcase.Catalog(t, func(request taskspec.TaskRecord, environment []string) (providercandidate.ProfileCandidate, error) {
		candidate, err := fixture.Candidate(request, environment)
		candidate.WritableRoots = []string{root}
		return candidate, err
	})
	deps := Dependencies{Catalog: catalog, Environment: []string{}}.normalized()
	requested := taskrequest.TaskConfig{Permission: config.ModeReadOnly, Budget: "1m"}
	request, err := admissionrequest.BuildRequest(strings.Repeat("0", 32), strings.Repeat("1", 32), "fixture:preflight", cwd, requested, []byte("preflight"), nil)
	if err != nil {
		t.Fatal(err)
	}
	observed, err := admissionstatic.Preflight(staticAdmissionOptions(deps), root, request)
	if observed.Stage != admissionstatic.PreflightPlacement || !errors.Is(err, providercontract.ErrProfileUnavailable) {
		t.Fatalf("placement identity/stage lost: stage=%v err=%v", observed.Stage, err)
	}
	result := preflight(Arguments{Values: commandinput.Values{Root: root, Cwd: cwd, Provider: request.Provider, Config: requested}}, deps)
	if result.code != 2 || result.response.Status != capabilityview.PreflightUnsupported || result.response.Capability == nil || result.response.Capability.ReasonCode != "state_placement_rejected" {
		t.Fatalf("public preflight lost placement rejection: %+v", result)
	}
	if fixture.Finalized() != 0 {
		t.Fatalf("finalized rejected placement %d times", fixture.Finalized())
	}
}
