package testsupport

import (
	"github.com/hishamkaram/delegation-layer/internal/pueue/pathcontext"
)

func FixedResolution() pathcontext.Context {
	return pathcontext.Context{OS: "linux", Home: "/home/person", DataLocalDirectory: "/home/person/.local/share", ConfigDirectory: "/home/person/.config", RuntimeDirectory: "/run/user/1000", Username: "person", Cwd: "/work"}
}
