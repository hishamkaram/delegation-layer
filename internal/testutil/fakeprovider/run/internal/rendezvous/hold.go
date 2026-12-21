package rendezvous

import (
	"errors"
	"fmt"
	"os"
	"time"

	fixtureconfig "github.com/hishamkaram/delegation-layer/internal/testutil/fakeprovider/config"
	"github.com/hishamkaram/delegation-layer/internal/testutil/fakeprovider/run/internal/artifact"
)

func Hold(cfg fixtureconfig.ProviderConfig) error {
	if cfg.RendezvousPath == "" {
		timer := time.NewTimer(time.Duration(cfg.LifetimeMS) * time.Millisecond)
		defer timer.Stop()
		<-timer.C
		return nil
	}
	waiting := cfg.RendezvousPath + ".waiting"
	receipt := []byte(fmt.Sprintf("%d:waiting\n", os.Getpid()))
	if err := artifact.Atomic(waiting, receipt); err != nil {
		return err
	}
	deadline := time.NewTimer(time.Duration(cfg.LifetimeMS) * time.Millisecond)
	defer deadline.Stop()
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()
	for {
		if _, err := os.Stat(cfg.RendezvousPath + ".release"); err == nil {
			return nil
		} else if !errors.Is(err, os.ErrNotExist) {
			return err
		}
		select {
		case <-deadline.C:
			return nil
		case <-ticker.C:
		}
	}
}
