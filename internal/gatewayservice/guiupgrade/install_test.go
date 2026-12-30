package guiupgrade_test

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strconv"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/gatewayservice"
	servicedef "github.com/hishamkaram/delegation-layer/internal/gatewayservice/definition"
	"github.com/hishamkaram/delegation-layer/internal/gatewayservice/guiupgrade"
	"github.com/hishamkaram/delegation-layer/internal/gatewayservice/internal/profilefixture"
	"github.com/hishamkaram/delegation-layer/internal/gatewayservice/internal/upgradefixture"
	"github.com/hishamkaram/delegation-layer/internal/testutil/hanglimit"
)

// initialManager represents a live GUI domain with no service registered.
// Install must only probe. Its returned service name identifies the exact
// target whose absence the probe reported.
type initialManager struct {
	domain string
	target string
}

func (r *initialManager) Run(context.Context, string, []string) (gatewayservice.Result, error) {
	return gatewayservice.Result{}, errors.New("unexpected command during GUI install")
}

func (r *initialManager) Probe(ctx context.Context, _ string, args []string) (int, error) {
	if err := ctx.Err(); err != nil {
		return -1, err
	}
	if len(args) != 2 || args[0] != "print" {
		return -1, fmt.Errorf("unexpected GUI install probe %q", args)
	}
	if args[1] == r.domain {
		return 0, nil
	}
	if r.target != "" && r.target != args[1] {
		return -1, fmt.Errorf("GUI install target changed to %q", args[1])
	}
	r.target = args[1]
	return 113, nil
}

func installedRequest(t *testing.T) guiupgrade.Request {
	t.Helper()
	layout := profilefixture.New(t)
	runner := &initialManager{domain: "gui/" + strconv.Itoa(os.Getuid())}
	ctx, cancel := context.WithTimeout(t.Context(), hanglimit.Duration)
	t.Cleanup(cancel)
	manager, err := gatewayservice.New(gatewayservice.Config{
		Platform: servicedef.MacOS, ProfileDirectory: layout.Profile, Executable: layout.Executable, Directory: layout.Units,
		ManagerExecutable: layout.Executable, UID: os.Getuid(), Path: profilefixture.RuntimePath, Runner: runner,
		RuntimeInactive: func(context.Context) (bool, error) { return true, nil },
	})
	if err != nil {
		t.Fatal(err)
	}
	status, err := manager.Install(ctx)
	if err != nil || !status.Installed || runner.target != runner.domain+"/"+status.Name {
		t.Fatalf("GUI install = %+v, target %s, err %v", status, runner.target, err)
	}
	path, found, err := manager.RuntimePATH(ctx)
	if err != nil || !found || path != profilefixture.RuntimePath {
		t.Fatalf("installed runtime PATH = %q, found %v, err %v", path, found, err)
	}
	return upgradefixture.Request(layout.Profile, layout.Executable)
}
