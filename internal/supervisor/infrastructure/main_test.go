package infrastructure

import (
	"os"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/pueue"
	"github.com/hishamkaram/delegation-layer/internal/testutil/raceenv"
)

func TestMain(m *testing.M) {
	if exit, handled := pueue.RunControlOwnerMode(os.Args[1:]); handled {
		os.Exit(exit)
	}
	raceenv.ShortenChildExits()
	os.Exit(m.Run())
}
