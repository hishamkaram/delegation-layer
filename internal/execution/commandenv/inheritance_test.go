package commandenv_test

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/execution"
	childenv "github.com/hishamkaram/delegation-layer/internal/execution/testsupport/providerchild/environment"
	"github.com/hishamkaram/delegation-layer/internal/execution/testsupport/runfixture"
	"github.com/hishamkaram/delegation-layer/internal/execution/testsupport/runtimefixture"
	taskmeta "github.com/hishamkaram/delegation-layer/internal/task/metarecord"
)

const (
	ambientMarker  = "ambient-marker"
	selectedMarker = "selected-marker"
)

func marker(value string) string { return childenv.MarkerName + "=" + value }

func configureEnvironmentProbe(environment []string) func(*taskmeta.MetaRecord, *execution.Plan) {
	return func(_ *taskmeta.MetaRecord, plan *execution.Plan) {
		plan.Arguments = append(plan.Arguments, childenv.ModeArgumentPrefix+childenv.Mode)
		plan.Environment = environment
	}
}

func runEnvironmentProbe(t *testing.T, configure func(*taskmeta.MetaRecord, *execution.Plan), opts execution.Options) (execution.Plan, string) {
	t.Helper()
	td, permit, plan, _ := runfixture.WithPlan(t, "echo", configure)
	result := execution.Run(td, permit, plan, opts)
	runfixture.AssertSuccess(t, result)
	return plan, string(runfixture.Payload(t, td, result.Outcome))
}

func shortTempDir(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp("", "dl-env-")
	runfixture.Require(t, err)
	t.Cleanup(func() { runfixture.Require(t, os.RemoveAll(dir)) })
	canonical, err := filepath.EvalSymlinks(dir)
	runfixture.Require(t, err)
	return canonical
}

func TestLaunchEnvironmentSelection(t *testing.T) {
	cases := []struct {
		name       string
		plan       []string
		inherited  []string
		wantMarker string
		pwdAdded   bool
	}{
		{"nil plan with empty selection inherits nothing", nil, []string{}, "unset", true},
		{"nil plan uses supplied selection", nil, []string{marker(selectedMarker)}, selectedMarker, true},
		{"explicit empty plan overrides non-empty selection", []string{}, []string{marker(selectedMarker)}, "unset", false},
		{"nil plan and nil option keep the standalone process default", nil, nil, ambientMarker, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv(childenv.MarkerName, ambientMarker)
			supplied := slices.Clone(tc.inherited)
			plan, got := runEnvironmentProbe(t, configureEnvironmentProbe(tc.plan), execution.Options{InheritedEnvironment: tc.inherited})
			wantPWD := "unset"
			if tc.pwdAdded {
				wantPWD = plan.Directory
			}
			if want := fmt.Sprintf("marker=%s\npwd=%s\n", tc.wantMarker, wantPWD); got != want {
				t.Fatalf("child observed %q, want %q", got, want)
			}
			if !slices.Equal(supplied, tc.inherited) || (supplied == nil) != (tc.inherited == nil) {
				t.Fatalf("Run mutated the supplied inherited environment: %v -> %v", supplied, tc.inherited)
			}
		})
	}
}

func TestNilPlanSuppliedSelectionResolvesInterpreterAndChildEnvironment(t *testing.T) {
	t.Setenv(childenv.MarkerName, ambientMarker)
	root := shortTempDir(t)
	binDir := filepath.Join(root, "bin")
	runfixture.Require(t, os.Mkdir(binDir, 0o700))
	shell, err := exec.LookPath("sh")
	runfixture.Require(t, err)
	shell, err = filepath.EvalSymlinks(shell)
	runfixture.Require(t, err)
	runfixture.Require(t, os.Symlink(shell, filepath.Join(binDir, "sh")))
	script := filepath.Join(root, "provider")
	content := []byte("#!/usr/bin/env sh\nprintf 'marker=%s path=%s\\n' \"$" + childenv.MarkerName + "\" \"$PATH\"\n")
	runfixture.Require(t, os.WriteFile(script, content, 0o700))
	selection := []string{"PATH=" + binDir, marker(selectedMarker)}
	_, got := runEnvironmentProbe(t, func(meta *taskmeta.MetaRecord, plan *execution.Plan) {
		meta.ProviderExecutable = script
		plan.Executable, plan.Arguments, plan.Environment = script, nil, nil
	}, execution.Options{InheritedEnvironment: selection})
	if want := fmt.Sprintf("marker=%s path=%s\n", selectedMarker, binDir); got != want {
		t.Fatalf("script observed %q, want %q", got, want)
	}
}

func TestPreflightRefreshKeepsSelectedInheritedScope(t *testing.T) {
	t.Setenv(childenv.MarkerName, ambientMarker)
	selection := []string{marker(selectedMarker)}
	opts := execution.Options{InheritedEnvironment: selection}
	opts.PreflightPlan = func(_ execution.PreflightScope, admitted execution.Plan) (execution.Plan, error) {
		t.Setenv(childenv.MarkerName, "changed-"+ambientMarker)
		selection[0] = marker("mutated-" + selectedMarker)
		return runtimefixture.Observed(admitted), nil
	}
	plan, got := runEnvironmentProbe(t, func(meta *taskmeta.MetaRecord, plan *execution.Plan) {
		runtimefixture.Pending(meta, plan)
		configureEnvironmentProbe(nil)(meta, plan)
	}, opts)
	if want := fmt.Sprintf("marker=%s\npwd=%s\n", selectedMarker, plan.Directory); got != want {
		t.Fatalf("refreshed launch observed %q, want %q", got, want)
	}
}
