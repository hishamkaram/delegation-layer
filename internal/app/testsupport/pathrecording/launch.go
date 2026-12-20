package pathrecording

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/componentfixture"

	admissionterminal "github.com/hishamkaram/delegation-layer/internal/admission/terminal"
	admissioneventfixture "github.com/hishamkaram/delegation-layer/internal/admission/testsupport/eventfixture"
	applaunch "github.com/hishamkaram/delegation-layer/internal/app/testsupport/launch"
	supervisorcleanup "github.com/hishamkaram/delegation-layer/internal/supervisor/cleanup"
	supervisorprivateadmission "github.com/hishamkaram/delegation-layer/internal/supervisor/privateadmission"
	supervisorfixtureexecutable "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/executable"
	supervisorfixturepaths "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/paths"
	supervisortimeout "github.com/hishamkaram/delegation-layer/internal/supervisor/timeout"

	"github.com/hishamkaram/delegation-layer/internal/supervisor/installation"
	workspacesupervisor "github.com/hishamkaram/delegation-layer/internal/workspaces/supervisor"

	inspectioncontract "github.com/hishamkaram/delegation-layer/internal/inspection/contract"
	"github.com/hishamkaram/delegation-layer/internal/pueue"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

// The recording client wraps the canonical terminal-event fake supervisor. It
// writes the PATH each queue add was launched with beside the private
// configuration, so the probe needs no variable outside the control allowlist.
const pathRecordingSupervisorClient = `#!/bin/sh
case "${3-}" in
  add) [ "${4-}" = --help ] || printf '%s' "${PATH-unset}" > "${2%/*}/capture-add-path" ;;
esac
exec "${0%/*}/fixture-pueue" "$@"
`

func Bind(t *testing.T, owner *componentfixture.Owner, store *taskdir.Store) supervisorref.SupervisorRef {
	t.Helper()
	bundle := filepath.Join(owner.Base(), "pair")
	clientPath, daemonPath := filepath.Join(bundle, "pueue"), filepath.Join(bundle, "pueued")
	admissioneventfixture.WriteTerminalEventInspectionSupervisorExecutables(t, filepath.Join(bundle, "fixture-pueue"), daemonPath)
	supervisorfixtureexecutable.WriteExecutable(t, clientPath, pathRecordingSupervisorClient)
	cleanup := supervisorcleanup.NewCleanup(admissionterminal.TerminalEvidence{}, workspacesupervisor.InspectPrivateOperation)
	options := pueue.Options{
		ObservationTimeout: inspectioncontract.AdmissionTimeout, Environment: os.Environ(), ControlOwnerExecutable: applaunch.Executable(t),
		SuccessfulCleanupAuthorizer: cleanup.AuthorizeSuccessfulCleanup, PrivateTerminalEvidencePreparer: cleanup.PrepareTerminalEvidence,
	}
	bootstrap, err := owner.BindPrivate(t.Context(), clientPath, daemonPath, options)
	if err != nil {
		t.Fatal(err)
	}
	owner.Listen(t, bootstrap.Binding().Endpoint)
	control, cancelControl := supervisortimeout.ControlContextWithParent(t.Context(), options)
	defer cancelControl()
	firstWait := len(owner.DaemonWaits())
	client, err := supervisorprivateadmission.PreparePrivateAdmissionSupervisorContext(control, installation.ExecutableLookup{InitialExecutable: clientPath}, store, owner.SetupOptions(options))
	owner.OwnClient(client, err)
	owner.OwnDaemonClients(client, firstWait)
	if err != nil {
		t.Fatal(err)
	}
	return client.Binding()
}

// Select is the caller's environment with a PATH that
// differs from the ambient process PATH, which the test replaces as well.
func Select(t *testing.T) (environment []string, selected, ambient string) {
	t.Helper()
	inherited := os.Getenv("PATH")
	base := supervisorfixturepaths.CanonicalTempDir(t)
	selected = filepath.Join(base, "selected-bin") + string(os.PathListSeparator) + inherited
	ambient = filepath.Join(base, "ambient-bin") + string(os.PathListSeparator) + inherited
	environment = slices.DeleteFunc(os.Environ(), func(entry string) bool { return strings.HasPrefix(entry, "PATH=") })
	environment = append(environment, "PATH="+selected)
	t.Setenv("PATH", ambient)
	return environment, selected, ambient
}
