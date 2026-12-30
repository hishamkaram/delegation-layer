package app

import (
	"context"
	"errors"
	"fmt"
	"os"

	"github.com/hishamkaram/delegation-layer/internal/alerts/setting"
	alertflags "github.com/hishamkaram/delegation-layer/internal/app/commandparser/alerts"
	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/statepath"
)

// alertsCommand reads or changes the choice of one state root. Reading creates
// nothing; a root that does not exist yet has the default choice.
func alertsCommand(a Arguments, deps storeDependencies) (result commandResult) {
	response := controlresponse.New("alerts")
	root, err := statepath.ResolveRoot(a.Root)
	if err != nil {
		return failed(response, err, 1)
	}
	changing := a.AlertsAction == "set"
	if _, err = os.Lstat(root); errors.Is(err, os.ErrNotExist) && !changing {
		saved := setting.Default()
		response.AlertSetting = &saved
		return commandResult{response: response}
	}
	store, err := openStore(root, deps, changing)
	if err != nil {
		return failed(response, err, 1)
	}
	defer func() { mergeCommandClose(&result, store.Close) }()
	response.RootID = store.RootID
	var saved setting.Setting
	if changing {
		saved, err = setting.Change(context.Background(), store, func(current setting.Setting) (setting.Setting, error) {
			return alertflags.Change(a.Values, current)
		})
	} else {
		saved, err = setting.Load(context.Background(), store)
	}
	if errors.Is(err, setting.ErrRefused) {
		return failed(response, err, 2)
	}
	if err != nil {
		return failed(response, fmt.Errorf("%w; if alerts/setting.json in the state root is damaged, remove it to return to the default choice", err), 1)
	}
	response.AlertSetting = &saved
	return commandResult{response: response}
}
