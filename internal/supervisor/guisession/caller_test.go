package guisession_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/supervisor/guisession"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/guisession/internal/callerfixture"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/guisession/internal/relay"
)

func TestEstablishWithoutHelperEndsAtDeadline(t *testing.T) {
	launcher := &callerfixture.Launcher{}
	fixture := callerfixture.New(t, launcher)
	fixture.Params.Deadline = time.Now().Add(150 * time.Millisecond)
	_, err := guisession.Establish(t.Context(), fixture.Params)
	if !errors.Is(err, guisession.ErrUnresolved) || !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("err %v", err)
	}
	fixture.RequireAreaEmpty(t)
}

func TestEstablishRefusesSharedRelayArea(t *testing.T) {
	launcher := &callerfixture.Launcher{}
	fixture := callerfixture.New(t, launcher)
	shared := filepath.Join(fixture.Root, relay.AreaName)
	if err := os.Mkdir(shared, 0o755); err != nil {
		t.Fatal(err)
	}
	// A restrictive umask must not make this deliberately shared fixture private.
	if err := os.Chmod(shared, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := guisession.Establish(t.Context(), fixture.Params); !errors.Is(err, guisession.ErrUnavailable) || !errors.Is(err, relay.ErrInsecureArea) {
		t.Fatalf("err %v", err)
	}
	if len(launcher.Submitted) != 0 {
		t.Fatal("job submitted through a shared relay area")
	}
}
