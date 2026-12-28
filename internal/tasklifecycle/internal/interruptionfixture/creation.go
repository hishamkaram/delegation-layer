// Package interruptionfixture stops task creation at a chosen record and serves
// the retry that must finish it.
package interruptionfixture

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	admissionprofile "github.com/hishamkaram/delegation-layer/internal/admission/profile"
	guardianfixture "github.com/hishamkaram/delegation-layer/internal/guardian/testsupport"
	commonprovider "github.com/hishamkaram/delegation-layer/internal/provider"
	providercandidate "github.com/hishamkaram/delegation-layer/internal/provider/candidate"
	providercontract "github.com/hishamkaram/delegation-layer/internal/provider/contract"
	supervisorfixtureexecutable "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/executable"
	supervisorfixturegeneration "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/generation"
	supervisorfixturepaths "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/paths"
	"github.com/hishamkaram/delegation-layer/internal/task"
	execidentity "github.com/hishamkaram/delegation-layer/internal/task/executable"
	taskmeta "github.com/hishamkaram/delegation-layer/internal/task/metarecord"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
	taskworkspace "github.com/hishamkaram/delegation-layer/internal/task/workspacebinding"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/faultfixture"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/dispatchrequest"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/dispatchscope"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/internal/arrivalfixture"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/internal/dispatchfixture"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/internal/probefixture"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/internal/profilefixture"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/internal/teamfixture"
	workspace "github.com/hishamkaram/delegation-layer/internal/workspace/contract"
	registrationcontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/registration"
	usecontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/use"
	workspaceoperation "github.com/hishamkaram/delegation-layer/internal/workspace/operation"
	workspaceresource "github.com/hishamkaram/delegation-layer/internal/workspace/resource"
	workspacecontainer "github.com/hishamkaram/delegation-layer/internal/workspace/resource/container"
	workspacedispatch "github.com/hishamkaram/delegation-layer/internal/workspaces/admission/dispatch"
	operationlife "github.com/hishamkaram/delegation-layer/internal/workspaces/testsupport/lifetime"
	"github.com/hishamkaram/delegation-layer/internal/workspaces/testsupport/mapping"
	operationfixture "github.com/hishamkaram/delegation-layer/internal/workspaces/testsupport/operation"
)

var (
	ErrCreationStopped    = errors.New("creation stopped")
	ErrSubmissionBoundary = errors.New("fixture submission boundary")
)

type stopBeforeRecord struct {
	faultfixture.BaseFaultInjector
	name string
}

func (s *stopBeforeRecord) OnLink(_, destination string) error {
	if filepath.Base(destination) == s.name {
		return ErrCreationStopped
	}
	return nil
}

// StopBefore ends a creation before it publishes the named record.
func StopBefore(name string) taskdir.FaultInjector { return &stopBeforeRecord{name: name} }

// Host is a usable supervisor and runner. Its dispatches stop after the task
// records are written, before a queue row or provider.
type Host struct {
	ConfigPath string

	supervisor, runner string
}

func NewHost(t *testing.T) Host {
	t.Helper()
	base := supervisorfixturepaths.CanonicalTempDir(t)
	supervisor, configPath := probefixture.Supervisor(t, base)
	runner := filepath.Join(base, "inert-runner")
	supervisorfixtureexecutable.WriteExecutable(t, runner, "#!/bin/sh\nexit 64\n")
	return Host{ConfigPath: configPath, supervisor: supervisor, runner: runner}
}

// Options serves one dispatch of request in an existing store.
func (h Host) Options(t *testing.T, request dispatchrequest.DispatchRequest, catalog commonprovider.Catalog) dispatchscope.DispatchOptions {
	t.Helper()
	var adds atomic.Int32
	t.Cleanup(func() {
		if adds.Load() != 0 {
			t.Errorf("dispatch added %d queue rows", adds.Load())
		}
	})
	options := dispatchfixture.Options(request, h.supervisor, arrivalfixture.NewGate(t.Context(), 1), arrivalfixture.NewGate(t.Context(), 1), ErrSubmissionBoundary, &adds)
	options.Catalog = catalog
	options.OpenStore = func(root string, _ bool) (*taskdir.Store, error) { return taskdir.OpenStore(root) }
	options.Creation.Admission.Supervisor.RunnerExecutable = h.runner
	options.Creation.Admission.Profiles = admissionprofile.NewProfiles(candidates{context: t.Context(), runner: h.runner}, nil, []string{})
	options.Creation.Admission.DescribeProvider = func(id string) (providercontract.Description, error) {
		registration, err := options.Catalog.Lookup(id)
		return registration.Description, err
	}
	return options
}

// candidates prepares any number of times: automatic selection prepares once
// more than a named provider, and a complete task prepares its saved profile.
type candidates struct {
	context context.Context
	runner  string
}

func (c candidates) Current(request taskspec.TaskRecord, environment []string) (providercandidate.ProfileCandidate, error) {
	return profilefixture.Scheduler(arrivalfixture.NewGate(c.context, 1), c.runner).Current(request, environment)
}

func (c candidates) ForTask(request taskspec.TaskRecord, _ *taskmeta.MetaRecord, environment []string) (providercandidate.ProfileCandidate, bool, error) {
	candidate, err := c.Current(request, environment)
	return candidate, false, err
}

// ProvisionedWorkspace leaves the open admission reservation of a process that
// ended after provisioning.
func ProvisionedWorkspace(t *testing.T, fixture teamfixture.Fixture, request dispatchrequest.DispatchRequest) (*taskworkspace.WorkspaceBinding, string) {
	t.Helper()
	digest, err := workspacedispatch.DispatchDigest(dispatchrequest.WorkspaceDispatchRequest(request), request.TaskID, request.Cwd, fixture.Brief, time.Minute, nil)
	if err != nil {
		t.Fatal(err)
	}
	resource, workdir := mapping.Register(t, fixture.Store, registrationcontract.ResourceRequest{
		SchemaVersion: task.SchemaVersion, RootID: fixture.Store.RootID, WorkspaceID: strings.Repeat("e", 32), TaskID: request.TaskID,
		RequestSHA256: digest, SourceCwd: request.Cwd, Container: workspacecontainer.Path(fixture.Store.Root, fixture.Store.RootID), BudgetNanos: int64(time.Minute),
	}, request.Cwd)
	reservation, err := resource.Reserve(t.Context(), usecontract.Subject{Kind: usecontract.SubjectAdmission, ID: request.TaskID, SHA256: digest})
	if err != nil {
		t.Fatal(err)
	}
	recordClosedProvisioning(t, fixture.Store, resource, reservation)
	return &taskworkspace.WorkspaceBinding{ID: resource.Request().WorkspaceID, Reservation: reservation.Sequence, RequestSHA256: digest, BudgetNanos: int64(time.Minute)}, workdir
}

// recordClosedProvisioning records the finished helper that registered the
// checkout. A retry reuses the checkout only once that helper has closed.
func recordClosedProvisioning(t *testing.T, store *taskdir.Store, resource *workspaceresource.Resource, reservation usecontract.Reservation) {
	t.Helper()
	proposed := workspace.OperationRequest{
		SchemaVersion: task.SchemaVersion, RootID: store.RootID, WorkspaceID: resource.Request().WorkspaceID, OperationID: guardianfixture.TaskID,
		Kind: workspace.OperationProvision, Subject: reservation.Subject, Deadline: time.Now().Add(time.Hour).UTC().Format(time.RFC3339Nano),
		WorkerExecutable: "/fixture/delegate-run", ExecutableIdentity: execidentity.ExecutableIdentityInstalledPathV1,
		Supervisor: supervisorfixturegeneration.ContinuationSupervisorRef(store.Root, strings.Repeat("a", 64), "unix:/fixture/pueue.sock"),
	}
	operation, err := workspaceoperation.OpenOperation(t.Context(), store, proposed)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := operation.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	if err = resource.RecordOperation(t.Context(), proposed); err != nil {
		t.Fatal(err)
	}
	operationlife.RunRealGuardianLifetime(t, store, operation, func() {
		if recordErr := operation.RecordResult(t.Context(), operationfixture.SucceededResult(operation)); recordErr != nil {
			t.Fatal(recordErr)
		}
	})
}
