package dispatchfixture

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	admissionpreparation "github.com/hishamkaram/delegation-layer/internal/admission/preparation"
	admissionprofile "github.com/hishamkaram/delegation-layer/internal/admission/profile"
	providercontract "github.com/hishamkaram/delegation-layer/internal/provider/contract"
	"github.com/hishamkaram/delegation-layer/internal/pueue"
	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	supervisorconfiguration "github.com/hishamkaram/delegation-layer/internal/supervisor/configuration"
	supervisorfixtureexecutable "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/executable"
	supervisorfixturepaths "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/paths"
	"github.com/hishamkaram/delegation-layer/internal/task/predicateref"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	taskrequest "github.com/hishamkaram/delegation-layer/internal/task/request"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/dispatchrequest"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/dispatchscope"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/internal/arrivalfixture"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/internal/profilefixture"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/internal/resourcefixture"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/taskcreation"
)

func Options(request dispatchrequest.DispatchRequest, supervisor string, preparation, persisted *arrivalfixture.Gate, stop error, adds *atomic.Int32) dispatchscope.DispatchOptions {
	environment := []string{"SCHEDULER_DISPATCH_CALLER=" + request.TaskID}
	return dispatchscope.DispatchOptions{
		OpenStore: func(root string, create bool) (*taskdir.Store, error) {
			if !create {
				return nil, errors.New("fresh dispatch did not request store initialization")
			}
			return taskdir.InitStore(root)
		},
		Resources: resourcefixture.Available{},
		Creation: taskcreation.CreationOptions{
			PublisherVersion: "scheduler-dispatch-fixture",
			Admission: admissionpreparation.PreparationOptions{
				Profiles: admissionprofile.NewProfiles(profilefixture.Scheduler(preparation, request.Selection.Runner), nil, environment),
				Supervisor: supervisorconfiguration.AdmissionOptions{
					InitialExecutable: supervisor, Environment: environment,
					Control: pueue.Options{Observer: func(event queueprotocol.CommandEvent) {
						if event.Stage == "entry" && len(event.Argv) > 3 && event.Argv[3] == "add" {
							adds.Add(1)
						}
					}},
				},
				DescribeProvider: func(id string) (providercontract.Description, error) {
					if id != predicateref.FixturePredicateRef().Adapter {
						return providercontract.Description{}, taskfault.ErrIdentityMismatch
					}
					return providercontract.Description{ID: id, SupportedModes: []string{"read-only"}}, nil
				},
			},
			// Fresh creation borrows its admission store; a second store open
			// for validation is a regression.
			OpenValidationStore: func(string) (*taskdir.Store, error) {
				return nil, errors.New("fresh dispatch opened a second validation store")
			},
			ObserveValidationRoot: func(_ context.Context, root string) (taskdir.RootPin, error) {
				if root != request.Root {
					return taskdir.RootPin{}, taskfault.ErrIdentityMismatch
				}
				if err := persisted.Wait(); err != nil {
					return taskdir.RootPin{}, err
				}
				return taskdir.RootPin{}, stop
			},
		},
	}
}

func Request(t *testing.T, root, configPath string, index int) dispatchrequest.DispatchRequest {
	t.Helper()
	workspace := supervisorfixturepaths.CanonicalTempDir(t)
	runner := filepath.Join(workspace, "inert-runner")
	supervisorfixtureexecutable.WriteExecutable(t, runner, "#!/bin/sh\nexit 64\n")
	return dispatchrequest.DispatchRequest{
		Root: root, TaskID: strings.Repeat(string("abcd"[index]), 32),
		Provider: predicateref.FixturePredicateRef().Adapter, Cwd: workspace,
		BriefBytes: []byte(fmt.Sprintf("independent dispatch brief %d\n", index)),
		Config: taskrequest.TaskConfig{
			Permission: "read-only", Budget: (time.Duration(index+1) * time.Minute).String(),
			Model: fmt.Sprintf("fixture-model-%d", index), Effort: fmt.Sprintf("fixture-effort-%d", index),
		},
		Selection: supervisorconfiguration.AdmissionSelection{Runner: runner, ConfigPath: configPath},
	}
}
