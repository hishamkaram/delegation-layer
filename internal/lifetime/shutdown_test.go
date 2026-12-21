//go:build linux || darwin

package lifetime_test

import (
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/lifetime"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/testsupport/leaseactor"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/testsupport/leasedriver"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/testsupport/leasefixture"
)

func leaseHost() leasefixture.Host {
	return leasefixture.Host{Kill: lifetime.KillLeaseFixture, Observe: lifetime.ObserveFixturePlacement}
}

func leaseDriver() leasedriver.Host {
	return leasedriver.Host{Kill: lifetime.KillLeaseFixture, Signal: lifetime.SignalHostFixture}
}

func TestShutdownLeaseNativeProof(t *testing.T)         { leaseHost().Prove(t) }
func TestManagedShutdownLeaseNativeProof(t *testing.T)  { leaseHost().ProveManaged(t) }
func TestManagedShutdownLeaseFixture(t *testing.T)      { leasefixture.ManagedActor(t) }
func TestShutdownLeaseFixture(t *testing.T)             { leaseactor.Run(t, lifetime.KillLeaseFixture) }
func TestShutdownLeaseDriverInterruption(t *testing.T)  { leaseDriver().Interrupt(t) }
func TestShutdownLeaseDriverCleanupFaults(t *testing.T) { leaseDriver().CleanupFaults(t) }
