package successorscope

import (
	"github.com/hishamkaram/delegation-layer/internal/pueue/supervisorroot"
	supervisorbinding "github.com/hishamkaram/delegation-layer/internal/supervisor/binding"
	supervisorconfiguration "github.com/hishamkaram/delegation-layer/internal/supervisor/configuration"
	supervisorconfigpath "github.com/hishamkaram/delegation-layer/internal/supervisor/configuration/configpath"
	supervisorlaunchscope "github.com/hishamkaram/delegation-layer/internal/supervisor/configuration/launchscope"
	infrabinding "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/binding"
	taskmeta "github.com/hishamkaram/delegation-layer/internal/task/metarecord"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/taskcreation"
)

// ForCreation binds a new continuation task's creation to the
// caller's captured launch scope, which Profiles already owns: that scope
// selects the provider profile, supervisor control, and detached maintenance.
// The predecessor's record only suppresses a scope DELEGATE_PUEUE_CONFIG that
// would retarget its private supervisor; an explicit --pueue-config and the
// saved supervisor binding are kept. A dispatch without a predecessor is
// returned unchanged.
func ForCreation(options taskcreation.CreationOptions, selection supervisorconfiguration.AdmissionSelection, root string, meta *taskmeta.MetaRecord) (taskcreation.CreationOptions, supervisorconfiguration.AdmissionSelection) {
	if meta == nil {
		return options, selection
	}
	scope := options.Admission.Profiles.Environment()
	options.Admission.Supervisor = supervisorlaunchscope.AdmissionOptionsForScope(options.Admission.Supervisor, scope, scope)
	selection.EnvironmentConfigPath = supervisorconfigpath.ContinuationConfigEnvironment(root, *meta, scope)
	return options, selection
}

// The immutable predecessor metadata owns this locator. Mark only a new saved
// private continuation; actual preparation stays after the final candidate
// merge and before successor metadata is created.
func ForAdmission(selection supervisorconfiguration.AdmissionSelection, root string, meta *taskmeta.MetaRecord) (supervisorconfiguration.AdmissionSelection, error) {
	if meta == nil || selection.SavedSupervisor == nil || !supervisorroot.IsPrivateConfig(root, selection.SavedSupervisor.ConfigPath) {
		return selection, nil
	}
	source, err := supervisorbinding.NewSavedBindingSource(meta.RootID, infrabinding.SavedBindingTaskMetadata, meta.TaskID, "", meta.SupervisorConfig)
	if err != nil {
		return selection, err
	}
	selection.ContinuationSource = source
	return selection, nil
}
