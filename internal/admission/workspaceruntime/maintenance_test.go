package workspaceruntime

import (
	"context"
	"slices"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/admission/internal/acceptance"
	admissionterminal "github.com/hishamkaram/delegation-layer/internal/admission/terminal"
	admissionterminalfixture "github.com/hishamkaram/delegation-layer/internal/admission/testsupport/terminalfixture"
	"github.com/hishamkaram/delegation-layer/internal/pueue"
	"github.com/hishamkaram/delegation-layer/internal/pueue/queueobservation"
	supervisorconfiguration "github.com/hishamkaram/delegation-layer/internal/supervisor/configuration"
)

func TestWorkspaceRuntimeMaintenanceLaunchUsesSelectedScope(t *testing.T) {
	t.Setenv("LANG", "issue91-ambient")
	tests := []struct {
		name        string
		environment []string
		maintenance []string
		want        []string
	}{
		{name: "captured scope", environment: []string{"LANG=issue91-selected", "SECRET_TOKEN=hidden", "PATH=/selected-bin"}, want: []string{"LANG=issue91-selected", "PATH=/selected-bin"}},
		{name: "explicit maintenance override", environment: []string{"LANG=issue91-selected"}, maintenance: []string{"LANG=issue91-explicit"}, want: []string{"LANG=issue91-explicit"}},
		{name: "explicit empty maintenance", environment: []string{"LANG=issue91-selected"}, maintenance: []string{}, want: []string{}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			_, operation, bound, job := admissionterminalfixture.NewRecordedTerminalCleanupFixture(t, admissionterminal.TerminalEvidence{})
			var received []string
			launches := 0
			control := pueue.Options{
				ObservationTimeout:            pueue.DefaultObservationTimeout,
				SuccessfulCleanupAuthorizer:   admissionterminalfixture.NewCleanup().AuthorizeSuccessfulCleanup,
				PrivateMaintenanceEnvironment: test.maintenance,
				PrivateMaintenanceLauncher: func(_ context.Context, _, _ string, environment []string) error {
					launches++
					received = slices.Clone(environment)
					return nil
				},
			}
			runtime := NewWorkspaceRuntime(supervisorconfiguration.AdmissionOptions{Environment: test.environment, Control: control})
			client, err := pueue.NewClient(bound.Binding(), runtime.controlOptions())
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() {
				if closeErr := client.Close(); closeErr != nil {
					t.Error(closeErr)
				}
			})
			observation := queueobservation.InspectionObservation{Binding: client.Binding(), Identity: operation.Request().SupervisorIdentity(), Job: job, Matched: true}
			if _, terminal, acceptErr := acceptance.Completed(t.Context(), operation, client, observation); acceptErr != nil || !terminal {
				t.Fatalf("accepted terminal observation terminal=%t err=%v", terminal, acceptErr)
			}
			// Report only the probed key: a failure may carry the inherited environment.
			if launches != 1 || received == nil || !slices.Equal(received, test.want) {
				t.Fatalf("maintenance launches=%d entries=%d ambientLANG=%t, want %q", launches, len(received), slices.Contains(received, "LANG=issue91-ambient"), test.want)
			}
		})
	}
}
