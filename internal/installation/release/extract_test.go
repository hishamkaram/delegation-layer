package release

import (
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"os"
	"slices"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/installation/diagnostic"
)

func TestInterruptedExtractionDoesNotReportStorageFailure(t *testing.T) {
	var archive bytes.Buffer
	stream := gzip.NewWriter(&archive)
	if err := stream.Close(); err != nil {
		t.Fatal(err)
	}
	root := testReleaseRoot(t)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	err := unpack(ctx, root, archive.Bytes())
	if !errors.Is(err, context.Canceled) || !slices.Equal(diagnostic.Codes(err), []diagnostic.Code{"upgrade_canceled"}) {
		t.Errorf("archive iteration lost interruption: %v", err)
	}
}

func TestSyncPreservesIndependentStorageAndInterruptionFaults(t *testing.T) {
	root := testReleaseRoot(t)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	err := syncRelease(ctx, root, root)
	if !errors.Is(err, context.Canceled) || !slices.Equal(diagnostic.Codes(err), []diagnostic.Code{"upgrade_canceled"}) {
		t.Errorf("successful sync misreported: %v", err)
	}
	closed, err := os.OpenRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err = closed.Close(); err != nil {
		t.Fatal(err)
	}
	err = syncRelease(ctx, root, closed)
	codes := diagnostic.Codes(err)
	if !errors.Is(err, context.Canceled) || !slices.Contains(codes, "upgrade_canceled") || !slices.Contains(codes, "release_storage_failed") {
		t.Errorf("lost storage failure alongside cancellation: %v", err)
	}
}

func testReleaseRoot(t *testing.T) *os.Root {
	t.Helper()
	root, err := os.OpenRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := root.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	return root
}
