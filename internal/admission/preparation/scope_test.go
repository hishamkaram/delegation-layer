package preparation

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/admission/internal/scopefixture"
	admissionprofile "github.com/hishamkaram/delegation-layer/internal/admission/profile"
	admissionruntimefixture "github.com/hishamkaram/delegation-layer/internal/admission/testsupport/runtimefixture"
	admissionstagefixture "github.com/hishamkaram/delegation-layer/internal/admission/testsupport/stagefixture"
	providercandidate "github.com/hishamkaram/delegation-layer/internal/provider/candidate"
	supervisorconfiguration "github.com/hishamkaram/delegation-layer/internal/supervisor/configuration"
	supervisorlaunchscope "github.com/hishamkaram/delegation-layer/internal/supervisor/configuration/launchscope"
	supervisorfixtureinspection "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/inspection"
	supervisorfixturepaths "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/paths"
	taskmeta "github.com/hishamkaram/delegation-layer/internal/task/metarecord"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
)

type staticCandidateSource struct {
	candidate providercandidate.ProfileCandidate
}

func (source staticCandidateSource) Current(taskspec.TaskRecord, []string) (providercandidate.ProfileCandidate, error) {
	return source.candidate, nil
}

func (source staticCandidateSource) ForTask(taskspec.TaskRecord, *taskmeta.MetaRecord, []string) (providercandidate.ProfileCandidate, bool, error) {
	return source.candidate, false, nil
}

func TestPrepareBindsFreshInspectionControlToSelectedScope(t *testing.T) {
	base := supervisorfixturepaths.CanonicalTempDir(t)
	selectedTmp, callerTmp, ambientTmp := filepath.Join(base, "selected-tmp"), filepath.Join(base, "caller-tmp"), filepath.Join(base, "ambient-tmp")
	for _, directory := range []string{selectedTmp, callerTmp, ambientTmp} {
		if err := os.Mkdir(directory, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	path := os.Getenv("PATH")
	selected := []string{"PATH=" + path, "TMPDIR=" + selectedTmp}
	tests := []struct {
		name       string
		supervisor func(supervisorconfiguration.AdmissionOptions) supervisorconfiguration.AdmissionOptions
		want       string
	}{
		{name: "fresh admission uses the captured scope", supervisor: func(options supervisorconfiguration.AdmissionOptions) supervisorconfiguration.AdmissionOptions {
			return options
		}, want: selectedTmp},
		{name: "prebound continuation control is kept", supervisor: func(options supervisorconfiguration.AdmissionOptions) supervisorconfiguration.AdmissionOptions {
			return supervisorlaunchscope.AdmissionOptionsForScope(options, []string{"PATH=" + path, "TMPDIR=" + callerTmp}, selected)
		}, want: callerTmp},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			probe := writeTMPDIRProbeSupervisor(t)
			store := supervisorfixtureinspection.NewInspectionStore(t)
			request := supervisorfixtureinspection.NewInspectionRequest(t, store)
			t.Setenv("TMPDIR", ambientTmp)
			options := PreparationOptions{
				Profiles:           admissionprofile.NewProfiles(staticCandidateSource{candidate: scopefixture.Candidate(request)}, nil, selected),
				Supervisor:         test.supervisor(supervisorconfiguration.AdmissionOptions{InitialExecutable: probe.executable, Environment: selected}),
				ReportStageCleanup: admissionstagefixture.DiscardStageCleanup,
			}
			selection := supervisorconfiguration.AdmissionSelection{ConfigPath: probe.configPath, Runner: writeScopeRunner(t), RunnerOwnership: taskmeta.RunnerOwnershipCustom}
			_, err := Prepare(selection, options, store, request)
			if err == nil {
				t.Fatal("probe supervisor unexpectedly completed admission")
			}
			if got := probe.seen(t, err); got != test.want {
				t.Fatalf("admission supervisor control launched with TMPDIR=%q, want %q (ambient %q)", got, test.want, ambientTmp)
			}
		})
	}
}

type tmpdirProbeSupervisor struct {
	executable string
	configPath string
}

// writeTMPDIRProbeSupervisor writes the TMPDIR-recording probe supervisor
// with an external configuration and clears its bind-time observation.
func writeTMPDIRProbeSupervisor(t *testing.T) tmpdirProbeSupervisor {
	t.Helper()
	base := supervisorfixturepaths.CanonicalTempDir(t)
	probe := tmpdirProbeSupervisor{executable: filepath.Join(base, "pueue"), configPath: filepath.Join(base, "pueue.json")}
	if err := os.WriteFile(probe.executable, []byte(scopefixture.TMPDIRProbeScript), 0o700); err != nil {
		t.Fatal(err)
	}
	admissionruntimefixture.WriteUncertainGroupSupervisorConfig(t, base, probe.configPath, "scope", filepath.Join(base, "status.json"), filepath.Join(base, "status-after.json"))
	return probe
}

func (probe tmpdirProbeSupervisor) seen(t *testing.T, admissionErr error) string {
	t.Helper()
	got, err := os.ReadFile(filepath.Join(filepath.Dir(probe.executable), "tmpdir-seen"))
	if err != nil {
		t.Fatalf("probe supervisor was not launched (admission error %v): %v", admissionErr, err)
	}
	return string(got)
}

func writeScopeRunner(t *testing.T) string {
	t.Helper()
	runner := filepath.Join(supervisorfixturepaths.CanonicalTempDir(t), "delegate-run")
	if err := os.WriteFile(runner, []byte("#!/bin/sh\nexit 0\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	return runner
}
