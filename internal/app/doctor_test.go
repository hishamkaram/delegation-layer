package app

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/preflightcase"

	"github.com/hishamkaram/delegation-layer/internal/app/commandinput"
	doctorfixture "github.com/hishamkaram/delegation-layer/internal/app/doctor/testsupport"
	providercandidate "github.com/hishamkaram/delegation-layer/internal/provider/candidate"
	providercontract "github.com/hishamkaram/delegation-layer/internal/provider/contract"

	"github.com/hishamkaram/delegation-layer/internal/config"
	taskrequest "github.com/hishamkaram/delegation-layer/internal/task/request"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
)

func TestDoctorProviderStaticAdmissionKeepsAuthenticationUnknown(t *testing.T) {
	for _, fault := range []error{nil, providercontract.ErrAuthenticationBlocked} {
		fixture := preflightcase.Fixture{Cwd: t.TempDir(), PrepareFault: fault}
		captured := false
		catalog := preflightcase.Catalog(t, func(request taskspec.TaskRecord, environment []string) (providercandidate.ProfileCandidate, error) {
			captured = len(environment) == 1 && environment[0] == "DOCTOR_SCOPE=selected" && request.RequestedConfig.Permission == config.ModeReadOnly
			return fixture.Candidate(request, environment)
		})
		root := filepath.Join(t.TempDir(), "state")
		report, code := observeDoctor(Arguments{Values: commandinput.Values{Root: root, Cwd: fixture.Cwd, Provider: "fixture:preflight", Config: taskrequest.TaskConfig{Permission: config.ModeReadOnly}}}, Dependencies{Catalog: catalog, Environment: []string{"DOCTOR_SCOPE=selected"}}.normalized(), doctorfixture.Bundle(t), nil)
		expected := 0
		if fault != nil {
			expected = 2
		}
		if code != expected || !captured || report.Provider.Authentication != "unknown" || report.Provider.Verification != "static_preflight" {
			t.Fatalf("provider report/capture: %+v code=%d captured=%v", report, code, captured)
		}
		if _, err := os.Lstat(root); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("created root: %v", err)
		}
	}
}

func TestDoctorIncompleteProviderErrorsPreserveEveryCause(t *testing.T) {
	var syntaxValue any
	syntaxErr := json.Unmarshal([]byte("{"), &syntaxValue)
	for _, fault := range []error{
		errors.Join(&os.PathError{Op: "stat", Path: "missing", Err: os.ErrNotExist}, &os.PathError{Op: "open", Path: "private", Err: os.ErrPermission}),
		syntaxErr,
	} {
		fixture := preflightcase.Fixture{Cwd: t.TempDir(), PrepareFault: fault}
		report, code := observeDoctor(Arguments{Values: commandinput.Values{Root: filepath.Join(t.TempDir(), "state"), Cwd: fixture.Cwd, Provider: "fixture:preflight", Config: taskrequest.TaskConfig{Permission: config.ModeReadOnly}}}, Dependencies{Catalog: preflightcase.Catalog(t, fixture.Candidate), Environment: []string{}}.normalized(), doctorfixture.Bundle(t), nil)
		if code != 1 || report.Provider.Status != "observation_incomplete" {
			t.Fatalf("incomplete cause hidden: %+v code=%d", report, code)
		}
	}
}

func TestDoctorPreservesActionableStaticProviderRejections(t *testing.T) {
	for _, test := range []struct {
		name             string
		fault            error
		placement        bool
		workspaceOverlap bool
		code             int
		reason, step     string
	}{
		{name: "authentication", fault: providercontract.ErrAuthenticationBlocked, code: 2, reason: "authentication_unavailable", step: "native login"},
		{name: "placement", placement: true, code: 2, reason: "state_placement_rejected", step: "state root outside"},
		{name: "workspace overlap", workspaceOverlap: true, code: 2, reason: "state_placement_rejected", step: "state root outside"},
		{name: "authentication with incomplete read", fault: errors.Join(providercontract.ErrAuthenticationBlocked, &os.PathError{Op: "open", Path: "private", Err: os.ErrPermission}), code: 1, reason: "authentication_unavailable", step: "native login"},
	} {
		t.Run(test.name, func(t *testing.T) {
			root := filepath.Join(t.TempDir(), "state")
			fixture := preflightcase.Fixture{Cwd: t.TempDir(), PrepareFault: test.fault}
			if test.workspaceOverlap {
				root = filepath.Join(fixture.Cwd, "state")
			}
			catalog := preflightcase.Catalog(t, func(request taskspec.TaskRecord, environment []string) (providercandidate.ProfileCandidate, error) {
				candidate, err := fixture.Candidate(request, environment)
				if test.placement {
					candidate.WritableRoots = []string{root}
				}
				return candidate, err
			})
			report, code := observeDoctor(Arguments{Values: commandinput.Values{Root: root, Cwd: fixture.Cwd, Provider: "fixture:preflight", Config: taskrequest.TaskConfig{Permission: config.ModeReadOnly}}}, Dependencies{Catalog: catalog, Environment: []string{}}.normalized(), doctorfixture.Bundle(t), nil)
			if code != test.code || report.Provider.Authentication != "unknown" || len(report.Issues) != 1 || report.Issues[0].Code != test.reason || !strings.Contains(report.Issues[0].NextStep, test.step) {
				t.Fatalf("static facts/action lost: %+v code=%d", report, code)
			}
		})
	}
}
