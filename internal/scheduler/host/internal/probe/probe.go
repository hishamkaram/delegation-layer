// Package probe owns the single in-flight observation of the selected executables.
package probe

import (
	"context"
	"os"
	"slices"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/scheduler/host/installation"
	"github.com/hishamkaram/delegation-layer/internal/task"
)

const installationObservationTimeout = 100 * time.Millisecond

type installedFile struct {
	path     string
	role     string
	info     os.FileInfo
	captured bool
}

type installationObservation struct {
	files  []installedFile
	health installation.Health
}

// The service owns this probe and joins its sole in-flight goroutine under H.
// Timeouts bound observations, never filesystem I/O or the probe's ownership.
type Probe struct {
	files   []installedFile
	pending <-chan installationObservation
	stat    func(string) (os.FileInfo, error)
}

func New(executable, runner string, stat func(string) (os.FileInfo, error)) *Probe {
	files := []installedFile{{path: executable, role: "delegate"}, {path: runner, role: "delegate_run"}}
	return &Probe{files: files, stat: stat}
}

func (p *Probe) Start() {
	if p.pending != nil {
		return
	}
	done := make(chan installationObservation, 1)
	p.pending = done
	files, stat := slices.Clone(p.files), p.stat
	go func() { done <- observeInstallation(files, stat) }()
}

func observeInstallation(files []installedFile, stat func(string) (os.FileInfo, error)) installationObservation {
	health := installation.Health{State: "available"}
	for index, file := range files {
		current, err := stat(file.path)
		observation := installationFileHealth(file, current, err)
		if !file.captured {
			files[index].captured = true
			if observation.State == "available" {
				files[index].info = current
			}
		}
		// Keep the first failed role in the immutable selection order.
		if health.State == "available" && observation.State != "available" {
			health = observation
		}
	}
	return installationObservation{files: files, health: health}
}

func installationFileHealth(file installedFile, current os.FileInfo, err error) installation.Health {
	observation := installation.Health{State: "degraded", Role: file.role}
	switch {
	case task.RecordAbsent(err):
		observation.Reason = "installation_missing"
	case err != nil:
		observation.State, observation.Reason = "unknown", "installation_observation_incomplete"
	case !current.Mode().IsRegular() || current.Mode().Perm()&0o111 == 0:
		observation.Reason = "installation_unusable"
	case file.captured && file.info == nil:
		observation.State, observation.Reason = "unknown", "installation_baseline_unavailable"
	case file.info != nil && !sameInstalledFile(file.info, current):
		observation.Reason = "installation_changed"
	default:
		return installation.Health{State: "available"}
	}
	return observation
}

func sameInstalledFile(before, after os.FileInfo) bool {
	return os.SameFile(before, after) && before.Mode() == after.Mode() && before.Size() == after.Size() && before.ModTime().Equal(after.ModTime())
}

func (p *Probe) Observe(ctx context.Context, stopping bool) installation.Health {
	if stopping {
		return installation.Stopping()
	}
	owned := p.pending == nil
	p.Start()
	timer := time.NewTimer(installationObservationTimeout)
	defer timer.Stop()
	for {
		select {
		case result := <-p.pending:
			baseline := !p.files[0].captured
			p.files, p.pending = result.files, nil
			if baseline || !owned {
				p.Start()
				owned = true
				continue
			}
			return result.health
		case <-timer.C:
			return installation.Health{State: "unknown", Reason: "installation_probe_pending"}
		case <-ctx.Done():
			return installation.Health{State: "unknown", Reason: "installation_probe_pending"}
		}
	}
}

// Join drains the outstanding observation while the service keeps answering
// requests under the host lease. The probe never receives the host or its lease.
func Join[T any](p *Probe, requests <-chan T, reply func(T)) {
	if p == nil || p.pending == nil {
		return
	}
	for {
		select {
		case <-p.pending:
			p.pending = nil
			return
		case request := <-requests:
			reply(request)
		}
	}
}
