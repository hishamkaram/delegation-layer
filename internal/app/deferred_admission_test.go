package app

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	admissionprofile "github.com/hishamkaram/delegation-layer/internal/admission/profile"
	admissionprofilefixture "github.com/hishamkaram/delegation-layer/internal/admission/testsupport/profilefixture"
	"github.com/hishamkaram/delegation-layer/internal/admission/testsupport/runtimefixture"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/inspectioncandidate"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/testfile"
	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/execution"
	execoutcome "github.com/hishamkaram/delegation-layer/internal/execution/outcome"
	providercandidate "github.com/hishamkaram/delegation-layer/internal/provider/candidate"
	providercli "github.com/hishamkaram/delegation-layer/internal/provider/cli"
	providercontract "github.com/hishamkaram/delegation-layer/internal/provider/contract"
	providerfacts "github.com/hishamkaram/delegation-layer/internal/provider/facts"
	providerinspection "github.com/hishamkaram/delegation-layer/internal/provider/inspection"
	providerprofile "github.com/hishamkaram/delegation-layer/internal/provider/profile"
	inspectionfixture "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/inspection"
	supervisorfixturepaths "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/paths"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/metarecord"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
	"github.com/hishamkaram/delegation-layer/internal/task/startedrecord"
	tasktaskmeta "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/taskmeta"
	"github.com/hishamkaram/delegation-layer/internal/testutil/resourcecheck"
)

func TestPendingRuntimeAdmissionSurvivesExecutableRefreshAndRechecksPayload(t *testing.T) {
	for _, name := range []string{"relinked executable", "unchanged launcher compatible payload", "unchanged launcher incompatible payload"} {
		t.Run(name, func(t *testing.T) { testPendingRuntimeUpgrade(t, name) })
	}
}

func testPendingRuntimeUpgrade(t *testing.T, name string) {
	t.Helper()
	store := inspectionfixture.NewInspectionStore(t)
	request := inspectionfixture.NewInspectionRequest(t, store)
	directory := supervisorfixturepaths.CanonicalTempDir(t)
	versionPath, helpPath := filepath.Join(directory, "version"), filepath.Join(directory, "help")
	testfile.Write(t, versionPath, []byte("provider-v1\n"))
	testfile.Write(t, helpPath, []byte("--run\n"))
	oldPath := filepath.Join(directory, "provider-old")
	writeRuntimeUpgradeLauncher(t, oldPath, versionPath, helpPath)
	admitted := runtimeUpgradeCandidate(t, request, oldPath)
	profile, err := admitted.AdmissionProfile(request)
	admissionprofilefixture.RequireAppTest(t, err)
	supervisor, _, _ := runtimefixture.NewUncertainGroupSupervisor(t, store.RootID)
	meta := tasktaskmeta.NewMeta(request, profile, supervisor.Binding(), "", metarecord.RunnerOwnershipManaged, "app-test")
	td, err := store.CreateTask(request.TaskID, &request, []byte("inspection brief"), &meta)
	admissionprofilefixture.RequireAppTest(t, err)
	t.Cleanup(func() { admissionprofilefixture.RequireAppTest(t, td.Close()) })
	persistedRequest, persistedMeta, err := td.PreparedRecords()
	admissionprofilefixture.RequireAppTest(t, err)
	metadataBefore, err := os.ReadFile(filepath.Join(td.Dir, "meta.json"))
	admissionprofilefixture.RequireAppTest(t, err)
	currentPath := oldPath
	if name == "relinked executable" {
		currentPath = filepath.Join(directory, "provider-new")
		writeRuntimeUpgradeLauncher(t, currentPath, versionPath, helpPath)
		admissionprofilefixture.RequireAppTest(t, os.Remove(oldPath))
	}
	testfile.Write(t, versionPath, []byte("must-not-be-observed\n"))
	incompatible := name == "unchanged launcher incompatible payload"
	if incompatible {
		testfile.Write(t, helpPath, []byte("--different\n"))
	}
	current := runtimeUpgradeCandidate(t, request, currentPath)
	deps := Dependencies{ResourceChecker: resourcecheck.Clear(), Environment: os.Environ(), PrepareCandidate: func(taskspec.TaskRecord, []string) (providercandidate.ProfileCandidate, error) { return current, nil }}
	rebuilt, err := prepareMatchedProfile(deps, store.Root, *persistedRequest, *persistedMeta)
	admissionprofilefixture.RequireAppTest(t, err)
	permit, err := td.PrepareStart(0)
	admissionprofilefixture.RequireAppTest(t, err)
	starts := 0
	result := execution.Run(td, permit, rebuilt.Plan, execution.Options{
		PreflightPlan: func(scope execution.PreflightScope, _ execution.Plan) (execution.Plan, error) {
			return freshPreflightProfile(deps, store.Root, *persistedRequest, *persistedMeta, scope)
		},
		Hooks: execution.Hooks{Start: func(command *exec.Cmd) error { starts++; return command.Start() }},
	})
	admissionprofilefixture.RequireAppTest(t, errors.Join(result.Error, result.CleanupError, result.ReceiptError, result.StopError))
	assertPendingRuntimeUpgradeOutcome(t, td.Dir, result, incompatible, starts, currentPath)
	metadataAfter, err := os.ReadFile(filepath.Join(td.Dir, "meta.json"))
	admissionprofilefixture.RequireAppTest(t, err)
	if !bytes.Equal(metadataBefore, metadataAfter) {
		t.Fatal("runtime refresh mutated admission metadata")
	}
}

func assertPendingRuntimeUpgradeOutcome(t *testing.T, directory string, result execoutcome.Result, incompatible bool, starts int, executable string) {
	t.Helper()
	verdict, expectedStarts := task.VerdictCommitted, 1
	if incompatible {
		verdict, expectedStarts = task.VerdictRejected, 0
	}
	if result.Outcome == nil || result.Outcome.Verdict != verdict || starts != expectedStarts {
		t.Fatalf("runtime upgrade outcome=%+v starts=%d, want %s/%d", result, starts, verdict, expectedStarts)
	}
	if !incompatible {
		data, err := os.ReadFile(filepath.Join(directory, "provider.started.json"))
		admissionprofilefixture.RequireAppTest(t, err)
		var started startedrecord.ProviderStartedRecord
		admissionprofilefixture.RequireAppTest(t, controlrecord.DecodeStrict(data, &started))
		if started.ProviderExecutable != executable || started.ProviderVersion != "" || started.ProviderSHA256 != "" {
			t.Fatalf("launch did not record refreshed runtime: %+v", started)
		}
	}
}

func writeRuntimeUpgradeLauncher(t *testing.T, executable, version, help string) {
	t.Helper()
	quote := func(value string) string { return "'" + strings.ReplaceAll(value, "'", "'\\''") + "'" }
	source := fmt.Sprintf("#!/bin/sh\ncase ${1-} in\n--version) exec /bin/cat %s ;;\n--help) exec /bin/cat %s ;;\n*) exec /bin/cat ;;\nesac\n", quote(version), quote(help))
	admissionprofilefixture.RequireAppTest(t, os.WriteFile(executable, []byte(source), 0o700))
}

func runtimeUpgradeCandidate(t *testing.T, request taskspec.TaskRecord, executable string) providercandidate.ProfileCandidate {
	t.Helper()
	cli, err := providercli.LocateCLIPath(executable)
	admissionprofilefixture.RequireAppTest(t, err)
	definition, err := providerinspection.NewRuntimeInspectionDefinition(cli, request.CanonicalCwd, []string{"LANG=C"}, providercontract.RuntimeCapability{RequiredFlags: []string{"--run"}})
	admissionprofilefixture.RequireAppTest(t, err)
	capability, err := providerinspection.RuntimeCapabilityDigest(definition)
	admissionprofilefixture.RequireAppTest(t, err)
	build := func(version, pending string) providerprofile.PreparedProfile {
		profile := inspectioncandidate.Profile(request, request.CanonicalCwd, nil)
		profile.Plan.Executable = cli.Path
		profile.Plan.Arguments = []string{"--run"}
		profile.Plan.Environment = []string{"LANG=C"}
		profile.ObservedVersion, profile.RuntimePreflightSHA256 = version, pending
		return profile
	}
	return providercandidate.ProfileCandidate{
		Directory: request.CanonicalCwd, Inspection: &definition,
		Admit: func() (providerprofile.PreparedProfile, error) { return build("", capability), nil },
		Finalize: func(data json.RawMessage, _ time.Time) (providerprofile.PreparedProfile, error) {
			facts, decodeErr := providerfacts.DecodeInspectionFacts(data)
			if decodeErr != nil || facts.Runtime == nil {
				return providerprofile.PreparedProfile{}, task.ErrEvidenceFault
			}
			return build(facts.Runtime.Version, ""), nil
		},
	}
}

func TestPendingRuntimeAdmissionReconstructsFromTaskMetadataWithoutInspection(t *testing.T) {
	store := inspectionfixture.NewInspectionStore(t)
	request := inspectionfixture.NewInspectionRequest(t, store)
	candidate := pendingRuntimeCandidate(t, request)
	profile, err := admissionprofile.ProfileForAdmission(candidate, request, true)
	admissionprofilefixture.RequireAppTest(t, err)
	supervisor, _, _ := runtimefixture.NewUncertainGroupSupervisor(t, store.RootID)
	meta := tasktaskmeta.NewMeta(request, profile, supervisor.Binding(), "", metarecord.RunnerOwnershipManaged, "app-test")
	td, err := store.CreateTask(request.TaskID, &request, []byte("inspection brief"), &meta)
	admissionprofilefixture.RequireAppTest(t, err)
	t.Cleanup(func() { admissionprofilefixture.RequireAppTest(t, td.Close()) })
	persistedRequest, persistedMeta, err := td.PreparedRecords()
	admissionprofilefixture.RequireAppTest(t, err)
	if persistedMeta.RuntimePreflightSHA256 == "" || persistedMeta.ProviderVersion != "" {
		t.Fatalf("admission fabricated runtime verification: %+v", persistedMeta)
	}
	deps := Dependencies{ResourceChecker: resourcecheck.Clear(), Environment: os.Environ(), PrepareCandidate: func(taskspec.TaskRecord, []string) (providercandidate.ProfileCandidate, error) {
		return candidate, nil
	}}
	rebuilt, err := prepareMatchedProfile(deps, store.Root, *persistedRequest, *persistedMeta)
	admissionprofilefixture.RequireAppTest(t, err)
	if rebuilt.RuntimePreflightSHA256 != persistedMeta.RuntimePreflightSHA256 || rebuilt.ObservedVersion != "" ||
		rebuilt.Plan.RuntimePreflightSHA256 != persistedMeta.RuntimePreflightSHA256 {
		t.Fatalf("reconstruction lost pending authority: %+v", rebuilt)
	}
	if _, err = os.Lstat(filepath.Join(store.Root, "inspections")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("static admission created inspection state: %v", err)
	}
}

func TestPendingRuntimeCandidateRejectsChangedContractBeforeProbe(t *testing.T) {
	store := inspectionfixture.NewInspectionStore(t)
	request := inspectionfixture.NewInspectionRequest(t, store)
	candidate := pendingRuntimeCandidate(t, request)
	profile, err := candidate.AdmissionProfile(request)
	admissionprofilefixture.RequireAppTest(t, err)
	meta := metarecord.MetaRecord{RuntimePreflightSHA256: profile.RuntimePreflightSHA256, Environment: profile.Plan.Environment, EnvironmentRecorded: true}
	admissionprofilefixture.RequireAppTest(t, admissionprofile.ValidatePendingRuntimeCandidate(candidate, meta))
	for _, test := range []struct {
		name   string
		mutate func(*providerinspection.InspectionDefinition)
	}{
		{"capability", func(definition *providerinspection.InspectionDefinition) {
			definition.Runtime.RequiredFlags = []string{"--changed"}
		}},
		{"environment", func(definition *providerinspection.InspectionDefinition) {
			definition.Environment = []string{"LANG=en_US.UTF-8"}
		}},
		{"native projection", func(definition *providerinspection.InspectionDefinition) {
			definition.Project = func([]byte) (json.RawMessage, error) { return json.RawMessage(`{}`), nil }
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			changed := pendingRuntimeCandidate(t, request)
			test.mutate(changed.Inspection)
			if err := admissionprofile.ValidatePendingRuntimeCandidate(changed, meta); !errors.Is(err, taskfault.ErrIdentityMismatch) {
				t.Fatalf("changed contract passed before probe: %v", err)
			}
		})
	}
}

func pendingRuntimeCandidate(t *testing.T, request taskspec.TaskRecord) providercandidate.ProfileCandidate {
	t.Helper()
	candidate := inspectioncandidate.Runtime(t, request, "provider", "--run")
	capability, err := providerinspection.RuntimeCapabilityDigest(*candidate.Inspection)
	admissionprofilefixture.RequireAppTest(t, err)
	profile := inspectioncandidate.Profile(request, request.CanonicalCwd, nil)
	profile.Plan.Executable = candidate.Inspection.Executable
	profile.Plan.ExecutableSHA256 = candidate.Inspection.ExecutableSHA256
	profile.Plan.Environment = append([]string(nil), candidate.Inspection.Environment...)
	profile.ObservedVersion = ""
	profile.RuntimePreflightSHA256 = capability
	candidate.Admit = func() (providerprofile.PreparedProfile, error) { return profile, nil }
	candidate.Finalize = func(json.RawMessage, time.Time) (providerprofile.PreparedProfile, error) {
		return providerprofile.PreparedProfile{}, errors.New("unexpected inspection finalization")
	}
	return candidate
}
