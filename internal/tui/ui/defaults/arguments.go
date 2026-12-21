package defaults

import (
	"fmt"

	"github.com/hishamkaram/delegation-layer/internal/app"
)

// Command derives defaults from the same actual registration used by CLI/help.
func Command(path ...string) app.Arguments {
	a, err := app.CommandDefaults(path)
	if err != nil {
		panic(fmt.Sprintf("invalid built-in UI action %v: %v", path, err))
	}
	return a
}

func Scoped(root string, path ...string) app.Arguments {
	a := Command(path...)
	a.Root = root
	return a
}
