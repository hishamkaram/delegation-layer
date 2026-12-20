package controlwire

import (
	"path/filepath"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/privatepath"
	"github.com/hishamkaram/delegation-layer/internal/pueue/testsupport"
)

func TestControlOwnerShutdownRejectsRetargetedCommand(t *testing.T) {
	root := filepath.Join(testsupport.CanonicalTemp(t), "root")
	config := filepath.Join(root, privatepath.SupervisorDirectory, "pueue.yml")
	for _, test := range []struct {
		name      string
		arguments []string
		status    string
		index     int
	}{
		{name: "status", arguments: []string{"pueue", "-c", config, "status"}},
		{name: "extra argv", arguments: []string{"pueue", "-c", config, "shutdown", "extra"}},
		{name: "different config", arguments: []string{"pueue", "-c", config + "other", "shutdown"}},
		{name: "status owner", arguments: []string{"pueue", "-c", config, "shutdown"}, status: "4.0.4"},
		{name: "invalid descriptor", arguments: []string{"pueue", "-c", config, "shutdown"}, index: -1},
	} {
		t.Run(test.name, func(t *testing.T) {
			record := &Shutdown{Root: root, ConfigPath: config, Bootstrap: LeaseIdentity{Device: 1, Inode: 2}, LeaseIndex: test.index}
			if err := validateControlOwnerShutdown(Request{Arguments: test.arguments, StatusVersion: test.status, Shutdown: record}); err == nil {
				t.Fatal("retargeted command classified as exact private shutdown")
			}
		})
	}
}
