package connector

import (
	"context"
	"reflect"
	"slices"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/gatewaycommand/servicectl"
	"github.com/hishamkaram/delegation-layer/internal/gatewayservice/managerstate"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
)

type call struct{ executable, action string }

type Services struct {
	profile string
	calls   []call
}

func New(profile string) *Services { return &Services{profile: profile} }
func (s *Services) Called() bool   { return len(s.calls) != 0 }
func (s *Services) Calls() []call  { return slices.Clone(s.calls) }
func (s *Services) OnlyUninstalled(original string) bool {
	return len(s.calls) == 1 && s.calls[0] == (call{original, "uninstall"})
}

func (s *Services) Open(profile, executable string) (servicectl.Service, error) {
	if profile != s.profile {
		return nil, taskfault.ErrIdentityMismatch
	}
	return service{owner: s, executable: executable}, nil
}

func (s *Services) AssertHandoff(t *testing.T, original, selected string) {
	t.Helper()
	if len(s.calls) < 3 {
		t.Fatalf("missing connector service handoff calls: %+v", s.calls)
	}
	last := len(s.calls) - 2
	for _, recorded := range s.calls[:last] {
		if recorded != (call{original, "uninstall"}) {
			t.Fatalf("connector source changed before Native completion: %+v", s.calls)
		}
	}
	want := []call{{selected, "install"}, {selected, "start"}}
	if !reflect.DeepEqual(s.calls[last:], want) {
		t.Fatalf("connector restart lost exact source/order: %+v", s.calls)
	}
}

type service struct {
	owner      *Services
	executable string
}

func (s service) observe(ctx context.Context, action string) (managerstate.Status, error) {
	if err := ctx.Err(); err != nil {
		return managerstate.Status{}, err
	}
	s.owner.calls = append(s.owner.calls, call{s.executable, action})
	status := managerstate.Status{Name: "native-upgrade-fixture", State: managerstate.StateInactive}
	if action == "install" || action == "start" {
		status.Installed = true
	}
	if action == "start" {
		status.State = managerstate.StateRunning
	}
	return status, nil
}

func (s service) Install(ctx context.Context) (managerstate.Status, error) {
	return s.observe(ctx, "install")
}

func (s service) Start(ctx context.Context) (managerstate.Status, error) {
	return s.observe(ctx, "start")
}

func (s service) Stop(ctx context.Context) (managerstate.Status, error) {
	return s.observe(ctx, "stop")
}

func (s service) Status(ctx context.Context) (managerstate.Status, error) {
	return s.observe(ctx, "status")
}

func (s service) Uninstall(ctx context.Context) (managerstate.Status, error) {
	return s.observe(ctx, "uninstall")
}
