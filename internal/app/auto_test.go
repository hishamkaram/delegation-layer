package app

import (
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	admissionselection "github.com/hishamkaram/delegation-layer/internal/admission/selection"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/preflightcase"
	"github.com/hishamkaram/delegation-layer/internal/config"
	"github.com/hishamkaram/delegation-layer/internal/config/policy"
	"github.com/hishamkaram/delegation-layer/internal/execution"
	"github.com/hishamkaram/delegation-layer/internal/predicate"
	commonprovider "github.com/hishamkaram/delegation-layer/internal/provider"
	providercandidate "github.com/hishamkaram/delegation-layer/internal/provider/candidate"
	providercontract "github.com/hishamkaram/delegation-layer/internal/provider/contract"
	providerprofile "github.com/hishamkaram/delegation-layer/internal/provider/profile"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	effectivepolicy "github.com/hishamkaram/delegation-layer/internal/task/effective"
	"github.com/hishamkaram/delegation-layer/internal/task/predicateref"
	taskrequest "github.com/hishamkaram/delegation-layer/internal/task/request"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
	"github.com/hishamkaram/delegation-layer/internal/testutil/resourcecheck"
)

func TestSelectAutoProviderUsesStaticReadinessAndDefaultPermission(t *testing.T) {
	canonicalTempDir := func() string {
		t.Helper()
		path, err := config.CanonicalizePath(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		return path
	}
	workspace := canonicalTempDir()
	root := canonicalTempDir()
	runtimeRoot := canonicalTempDir()
	makeRegistration := func(id string, prepare providercandidate.PrepareCandidate) commonprovider.Registration {
		ref := preflightcase.Predicate(id)
		return commonprovider.Registration{
			Description: providercontract.Description{
				ID:               id,
				SupportedModes:   []string{config.ModeReadOnly},
				SupportedOptions: []string{providercontract.OptionContinuation},
				Continuation:     providercontract.ContinuationNative,
				ReadOnly:         providercontract.ReadOnlyCapability{Supported: true, Mechanism: providercontract.ReadOnlyNativePlan, Containment: providercontract.ReadOnlyProviderOwned},
				Runtime:          providercontract.RuntimeCapability{RequiredFlags: []string{"--test"}},
				Discoverable:     true,
			},
			Prepare:      prepare,
			Interpreters: []predicate.Interpreter{preflightcase.Reject(ref)},
		}
	}
	var calls []string
	prepare := func(request taskspec.TaskRecord, environment []string) (providercandidate.ProfileCandidate, error) {
		calls = append(calls, request.Provider)
		candidate := providercandidate.ProfileCandidate{
			Directory:     request.CanonicalCwd,
			WritableRoots: []string{filepath.Join(runtimeRoot, "provider-runtime")},
			Finalize: func(json.RawMessage, time.Time) (providerprofile.PreparedProfile, error) {
				if request.Provider == "alpha:run" {
					return providerprofile.PreparedProfile{}, errors.New("alpha unavailable")
				}
				return providerprofile.PreparedProfile{
					Plan:            execution.Plan{Executable: "/bin/provider", Directory: request.CanonicalCwd, Predicate: predicateref.PredicateRef{Adapter: request.Provider, Mode: request.Mode, Version: "1", SHA256: taskdigest.ComputeSHA256([]byte(request.Provider))}},
					ObservedVersion: "test-v1",
					Effective:       effectivepolicy.EffectiveConfig{Containment: "read-only", Approval: "test", Digest: taskdigest.ComputeSHA256([]byte("test-config"))},
					WritableRoots:   []string{filepath.Join(runtimeRoot, "provider-runtime")},
				}, nil
			},
		}
		return candidate, nil
	}
	catalog, err := commonprovider.NewCatalog(
		makeRegistration("zulu:run", prepare),
		makeRegistration("alpha:run", prepare),
	)
	if err != nil {
		t.Fatal(err)
	}
	deps := Dependencies{ResourceChecker: resourcecheck.Clear(), Catalog: catalog}.withCapturedEnvironment().normalized()
	choice, err := admissionselection.SelectAutoProvider(staticAdmissionOptions(deps), admissionselection.Request{
		Root: root, RootID: strings.Repeat("a", 32), TaskID: strings.Repeat("b", 32), Cwd: workspace,
		Config: taskrequest.TaskConfig{Budget: "1m"}, Brief: []byte("brief"), BudgetIntent: policy.ExplicitBudget,
	})
	if err != nil || choice.Provider != "zulu:run" {
		t.Fatalf("auto provider=%q err=%v calls=%v", choice.Provider, err, calls)
	}
	if !strings.EqualFold(strings.Join(calls, ","), "alpha:run,zulu:run") {
		t.Fatalf("providers were not tried in deterministic order: %v", calls)
	}
}
