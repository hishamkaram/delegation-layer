package savedtask

import (
	supervisorbinding "github.com/hishamkaram/delegation-layer/internal/supervisor/binding"
	configenv "github.com/hishamkaram/delegation-layer/internal/supervisor/configuration/environment"
	supervisorcontrol "github.com/hishamkaram/delegation-layer/internal/supervisor/control"
	infrabinding "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/binding"
	supervisortaskcontrol "github.com/hishamkaram/delegation-layer/internal/supervisor/taskcontrol"
	taskmeta "github.com/hishamkaram/delegation-layer/internal/task/metarecord"
)

func Configuration(meta *taskmeta.MetaRecord, configuration supervisortaskcontrol.TaskSupervisorObservationOptions) (supervisorcontrol.ControlRuntime, infrabinding.SavedBindingSource, error) {
	source := configuration.Source
	if source == (infrabinding.SavedBindingSource{}) {
		var err error
		source, err = supervisorbinding.NewSavedBindingSource(meta.RootID, infrabinding.SavedBindingTaskMetadata, meta.TaskID, "", meta.SupervisorConfig)
		if err != nil {
			return supervisorcontrol.ControlRuntime{}, infrabinding.SavedBindingSource{}, err
		}
	}
	options := configenv.OptionsWithEnvironment(configuration.Control, meta.Environment)
	return supervisorcontrol.ControlRuntime{Options: options, Lookup: configuration.Lookup, Routing: configuration.Routing}, source, nil
}
