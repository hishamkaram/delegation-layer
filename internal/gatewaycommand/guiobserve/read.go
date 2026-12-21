package guiobserve

import (
	"context"
	"errors"
	"runtime"
	"time"

	gatewayoptions "github.com/hishamkaram/delegation-layer/internal/gatewaycommand/options"

	"github.com/hishamkaram/delegation-layer/internal/gatewaycommand/guisource"

	gatewayreply "github.com/hishamkaram/delegation-layer/internal/gatewaycommand/reply"

	"github.com/hishamkaram/delegation-layer-gateway/deviceclient"
	"github.com/hishamkaram/delegation-layer/internal/gatewayservice/guiupgrade"
	guiobservation "github.com/hishamkaram/delegation-layer/internal/gatewayservice/guiupgrade/observation"
	"github.com/hishamkaram/delegation-layer/internal/pueue/upgradestate"
)

type guiObservationReader func(context.Context, guiobservation.GUIUpgradeInvocationComparison) (guiobservation.GUIUpgradeInvocationObservation, error)

func configuredGUIObservation(deps gatewayoptions.Dependencies, progress bool) guiObservationReader {
	if progress {
		if deps.GUIUpgradeProgress != nil {
			return deps.GUIUpgradeProgress.ObserveGUIUpgradeProgress
		}
	} else if deps.GUIUpgradeObserver != nil {
		return deps.GUIUpgradeObserver.ObserveGUIUpgradeInvocation
	}
	return nil
}

func Read(ctx context.Context, deps gatewayoptions.Dependencies, profile string, progress bool, local deviceclient.LocalContextInfo, executable string, response gatewayreply.Response) (gatewayreply.Response, error) {
	observation := guiobservation.GUIUpgradeInvocationObservation{State: "unobserved", ObservedAt: time.Now().UTC()}
	response.Upgrade.InvocationObservation = &observation
	read := configuredGUIObservation(deps, progress)
	if read == nil && runtime.GOOS != "darwin" {
		observation.State = "not_applicable"
		return response, nil
	}
	if err := guisource.Guard(ctx, deps.Predicates, local.DelegateRoot, local.DelegateRootContext); err != nil {
		return response, err
	}
	if read == nil {
		manager, err := deps.ServiceSelection(profile).Native(local.DelegateExecutable)
		if err != nil {
			return response, err
		}
		read = manager.ObserveGUIUpgradeInvocation
		if progress {
			read = manager.ObserveGUIUpgradeProgress
		}
	}
	comparison := guiobservation.GUIUpgradeInvocationComparison{Profile: profile, Root: local.DelegateRoot, ExpectedRoot: local.DelegateRootContext, SavedSource: guisource.FromLocal(local), Executable: executable}
	observation, err := read(ctx, comparison)
	if err == nil && observation.Progress != nil {
		err = validateGUIProgressOperations(observation.Progress)
	}
	if err != nil {
		observation.State, observation.Retained, observation.Progress = "unobserved", nil, nil
	}
	response.Upgrade.InvocationObservation = &observation
	return response, err
}

// Native owns operation-reference syntax; the command boundary validates both
// references before any JSON or human presentation, without copying its parser.
func validateGUIProgressOperations(progress *guiobservation.GUIUpgradeProgressFacts) error {
	references := []string{progress.ExpectedOperation}
	if progress.Result != nil {
		references = append(references, progress.Result.OperationID)
	}
	for _, reference := range references {
		if reference != "" {
			if _, err := upgradestate.ParseUpgradeOperationID(reference); err != nil {
				return errors.Join(guiupgrade.ErrRecord, err)
			}
		}
	}
	return nil
}
