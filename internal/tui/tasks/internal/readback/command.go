package readback

import (
	"github.com/hishamkaram/delegation-layer/internal/app"
)

func Command(a app.Arguments, command string, handle string) []string {
	return []string{"delegate", "--root", a.Root, command, handle, "--json"}
}
