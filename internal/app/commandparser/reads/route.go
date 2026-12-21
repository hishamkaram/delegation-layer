package reads

import (
	"errors"
	"flag"

	"github.com/hishamkaram/delegation-layer/internal/app/commandinput"
	"github.com/hishamkaram/delegation-layer/internal/app/commandparser/nativeread"
	"github.com/hishamkaram/delegation-layer/internal/app/commandparser/taskquery"
)

func Configure(a *commandinput.Values, path []string) {
	switch a.Command {
	case "filesystem":
		a.Filesystem.Operation = path[1]
	case "task-read":
		a.TaskRead.Operation = path[1]
	case "native-read":
		a.NativeRead.Operation = path[1]
	}
}

func Validate(a *commandinput.Values, fs *flag.FlagSet) error {
	if a.Root == "" {
		return errors.New("native reads require explicit --root ABS")
	}
	if a.Command == "task-read" {
		return taskquery.Validate(a, fs)
	}
	return nativeread.Validate(*a, fs.Args())
}
