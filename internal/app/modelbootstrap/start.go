package modelbootstrap

import (
	"github.com/hishamkaram/delegation-layer/internal/admission/failure"
	"github.com/hishamkaram/delegation-layer/internal/admission/supervisorbinding"
	providercandidate "github.com/hishamkaram/delegation-layer/internal/provider/candidate"
	"github.com/hishamkaram/delegation-layer/internal/pueue"
	"github.com/hishamkaram/delegation-layer/internal/pueue/supervisorroot"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/configuration"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/scheduling"
	supervisorselection "github.com/hishamkaram/delegation-layer/internal/supervisor/selection"
	supervisorsetup "github.com/hishamkaram/delegation-layer/internal/supervisor/setup"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

// Runtime binds model inspection to the command's captured supervisor selection.
type Runtime struct {
	Selection func() configuration.AdmissionSelection
	Options   func(pueue.Options) configuration.AdmissionOptions
	Private   func(pueue.Options) (*pueue.Client, error)
}

func (runtime Runtime) Start(store *taskdir.Store, candidate providercandidate.ProfileCandidate, control pueue.Options) (*pueue.Client, error) {
	options, err := supervisorbinding.SupervisorOptionsForCandidate(control, candidate)
	if err != nil {
		return nil, failure.WithStage("prepare-supervisor-options", err)
	}
	selection := runtime.Selection()
	privateSupervisor, err := supervisorselection.AdmissionUsesPrivateSupervisor(selection, store.Root)
	if err != nil {
		return nil, failure.WithStage("prepare-supervisor-options", err)
	}
	// Model discovery shares dispatch's private-supervisor bootstrap. A model
	// probe may not create a task record, but it must still migrate a changed
	// private daemon before it can inspect or start the queue.
	var supervisor *pueue.Client
	if privateSupervisor && selection.SavedSupervisor == nil {
		supervisor, err = runtime.Private(options)
	} else {
		supervisor, err = supervisorsetup.BindInitialWithStart(runtime.Selection(), runtime.Options(options), store.Root, candidate.Inspection == nil)
	}
	if err != nil {
		return supervisor, failure.WithStage("start-supervisor", err)
	}
	if selection.SavedSupervisor != nil && supervisorroot.IsPrivateConfig(store.Root, supervisor.Binding().ConfigPath) {
		if err = scheduling.EnsureAdmissionScheduling(store, supervisor, options); err != nil {
			return supervisor, failure.WithStage("start-supervisor", err)
		}
	}
	return supervisor, nil
}
