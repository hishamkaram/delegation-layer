package servicefixture

import (
	"context"
	"errors"

	"github.com/hishamkaram/delegation-layer/internal/gatewaycommand/servicectl"

	"github.com/hishamkaram/delegation-layer/internal/gatewayservice/managerstate"
)

type Factory struct{ Service servicectl.Service }

func (s Factory) Open(string, string) (servicectl.Service, error) { return s.Service, nil }

type Manager struct {
	Calls      []string
	InstallErr error
	StartErr   error
	StopErr    error
}

func (s *Manager) observe(ctx context.Context, action string, err error) (managerstate.Status, error) {
	if _, finite := ctx.Deadline(); !finite {
		return managerstate.Status{}, errors.New("service request has no deadline")
	}
	s.Calls = append(s.Calls, action)
	status := managerstate.Status{Installed: true, State: managerstate.StateRegistered}
	if action == "stop" || action == "uninstall" {
		status.State = managerstate.StateInactive
	}
	return status, err
}

func (s *Manager) Install(ctx context.Context) (managerstate.Status, error) {
	return s.observe(ctx, "install", s.InstallErr)
}

func (s *Manager) Start(ctx context.Context) (managerstate.Status, error) {
	return s.observe(ctx, "start", s.StartErr)
}

func (s *Manager) Stop(ctx context.Context) (managerstate.Status, error) {
	return s.observe(ctx, "stop", s.StopErr)
}

func (s *Manager) Status(ctx context.Context) (managerstate.Status, error) {
	return s.observe(ctx, "status", nil)
}

func (s *Manager) Uninstall(ctx context.Context) (managerstate.Status, error) {
	return s.observe(ctx, "uninstall", s.StopErr)
}
