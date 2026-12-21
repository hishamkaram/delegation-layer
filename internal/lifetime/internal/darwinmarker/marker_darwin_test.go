//go:build darwin

package darwinmarker

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/lifetime/internal/procargstest"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/scopeenv"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/scopeerr"
	"golang.org/x/sys/unix"
)

func TestDarwinProcessMarkerPermissionIsStrictOnlyForPendingStart(t *testing.T) {
	marked, err := classify(42, unix.EACCES, true)
	if marked || !errors.Is(err, scopeerr.ErrUnverifiableLaunch) {
		t.Fatalf("strict marker permission result = (%t, %v), want false/scopeerr.ErrUnverifiableLaunch", marked, err)
	}

	marked, err = classify(42, unix.EACCES, false)
	if marked || err != nil {
		t.Fatalf("ownerless marker permission result = (%t, %v), want false/nil", marked, err)
	}
}

func TestDarwinProcessMarkerExitIsKnownAbsent(t *testing.T) {
	marked, err := classify(42, unix.ESRCH, true)
	if marked || err != nil {
		t.Fatalf("exited marker result = (%t, %v), want false/nil", marked, err)
	}
}

func TestDarwinProcessMarkerRetriesTransientReadForSameProcess(t *testing.T) {
	expectedToken := "123:456"
	expectedMarker := scopeenv.Key + "=scope"
	reads := 0
	marked, err := observe(
		context.Background(),
		42,
		expectedToken,
		"scope",
		true,
		func(int) ([]byte, error) {
			reads++
			if reads == 1 {
				return nil, unix.EIO
			}
			return procargstest.Record([]string{"provider"}, []string{expectedMarker}), nil
		},
		func(int) (bool, bool, string, error) {
			return true, false, expectedToken, nil
		},
		func(context.Context, time.Duration) error { return nil },
	)
	if err != nil || !marked {
		t.Fatalf("transient marker result = (%t, %v), want true/nil", marked, err)
	}
	if reads != 2 {
		t.Fatalf("procargs reads = %d, want 2", reads)
	}
}

func TestDarwinProcessMarkerTreatsExitedTransientReadAsAbsent(t *testing.T) {
	reads := 0
	marked, err := observe(
		context.Background(),
		42,
		"123:456",
		"scope",
		true,
		func(int) ([]byte, error) {
			reads++
			return nil, unix.EINVAL
		},
		func(int) (bool, bool, string, error) {
			return false, false, "", nil
		},
		func(context.Context, time.Duration) error { return nil },
	)
	if err != nil || marked {
		t.Fatalf("exited transient marker result = (%t, %v), want false/nil", marked, err)
	}
	if reads != 1 {
		t.Fatalf("procargs reads = %d, want 1", reads)
	}
}

func TestDarwinProcessMarkerTreatsReusedPIDAsAbsent(t *testing.T) {
	marked, err := observe(
		context.Background(),
		42,
		"123:456",
		"scope",
		true,
		func(int) ([]byte, error) {
			return nil, unix.EIO
		},
		func(int) (bool, bool, string, error) {
			return true, false, "789:012", nil
		},
		func(context.Context, time.Duration) error { return nil },
	)
	if err != nil || marked {
		t.Fatalf("reused PID marker result = (%t, %v), want false/nil", marked, err)
	}
}

func TestDarwinProcessMarkerFailsAfterBoundedTransientReads(t *testing.T) {
	reads := 0
	waits := 0
	marked, err := observe(
		context.Background(),
		42,
		"123:456",
		"scope",
		true,
		func(int) ([]byte, error) {
			reads++
			return nil, unix.EIO
		},
		func(int) (bool, bool, string, error) {
			return true, false, "123:456", nil
		},
		func(context.Context, time.Duration) error {
			waits++
			return nil
		},
	)
	if marked || !errors.Is(err, unix.EIO) {
		t.Fatalf("persistent transient marker result = (%t, %v), want false/EIO", marked, err)
	}
	if reads != readAttempts {
		t.Fatalf("procargs reads = %d, want %d", reads, readAttempts)
	}
	if waits != readAttempts-1 {
		t.Fatalf("retry waits = %d, want %d", waits, readAttempts-1)
	}
}

func TestDarwinProcessMarkerTreatsPersistentTransientReadAsUnmarkedAfterLaunch(t *testing.T) {
	reads := 0
	marked, err := observe(
		context.Background(),
		42,
		"123:456",
		"scope",
		false,
		func(int) ([]byte, error) {
			reads++
			return nil, unix.EINVAL
		},
		func(int) (bool, bool, string, error) {
			return true, false, "123:456", nil
		},
		func(context.Context, time.Duration) error { return nil },
	)
	if err != nil || marked {
		t.Fatalf("post-launch transient marker result = (%t, %v), want false/nil", marked, err)
	}
	if reads != readAttempts {
		t.Fatalf("procargs reads = %d, want %d", reads, readAttempts)
	}
}

func TestDarwinProcessMarkerReportsIdentityInspectionFailure(t *testing.T) {
	identityErr := errors.New("identity unavailable")
	marked, err := observe(
		context.Background(),
		42,
		"123:456",
		"scope",
		true,
		func(int) ([]byte, error) {
			return nil, unix.EIO
		},
		func(int) (bool, bool, string, error) {
			return false, false, "", identityErr
		},
		func(context.Context, time.Duration) error { return nil },
	)
	if marked || !errors.Is(err, identityErr) {
		t.Fatalf("identity failure marker result = (%t, %v), want false/identity error", marked, err)
	}
}
