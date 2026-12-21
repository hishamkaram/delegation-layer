// Package protocol defines scheduler host identity, compatibility and externally visible status.
package protocol

import (
	"errors"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/scheduler/host/installation"
)

const ProtocolVersion = 1

var (
	ErrCleanupUnresolved = errors.New("scheduler child cleanup unresolved")
	ErrPending           = errors.New("scheduler host operation pending")
	ErrIncompatible      = errors.New("scheduler host protocol or definition incompatible")
	ErrIdentity          = errors.New("scheduler host identity changed")
)

type Identity struct {
	PID        int    `json:"pid"`
	StartToken string `json:"start_token"`
}

// Status is a projection of the host loop and exact owner observations. Ready
// requires both HostReady and available installation health in observations.
// No response grants launch authority to a client.
type Status struct {
	State        string               `json:"state"`
	HostReady    bool                 `json:"host_ready"`
	Health       *installation.Health `json:"health,omitempty"`
	Epoch        string               `json:"epoch,omitempty"`
	Attempt      uint64               `json:"attempt,omitempty"`
	Ready        bool                 `json:"ready"`
	Fault        bool                 `json:"fault,omitempty"`
	NextRetryAt  *time.Time           `json:"next_retry_at,omitempty"`
	LastError    string               `json:"last_error,omitempty"`
	StopAccepted bool                 `json:"stop_accepted"`
	Protocol     int                  `json:"protocol"`
	BuildID      string               `json:"build_id,omitempty"`
	Host         Identity             `json:"host"`
	Child        *Identity            `json:"child,omitempty"`
}

type StopResult struct {
	Status   Status
	Accepted bool
	Stopped  bool
}

func CheckCompatible(status Status) error {
	if status.Protocol != ProtocolVersion {
		return ErrIncompatible
	}
	return nil
}

// ApplyInstallationHealth derives readiness while preserving lifecycle facts.
func ApplyInstallationHealth(status Status, health installation.Health) Status {
	status.Health = &health
	status.Ready = status.HostReady && health.State == "available"
	if status.HostReady && health.State != "available" && !status.Fault {
		status.State, status.LastError = "degraded", health.Reason
	}
	return status
}
