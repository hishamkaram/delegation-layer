package capture

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"

	filereceipt "github.com/hishamkaram/delegation-layer/internal/remotefiles/capture/receipt"
	"github.com/hishamkaram/delegation-layer/internal/remotefiles/internal/fixture"
	"github.com/hishamkaram/delegation-layer/internal/remotefiles/manifest"
)

func TestCaptureSelectedFilesAndAbsenceWithoutApplyingChanges(t *testing.T) {
	source, destination := fixture.Root(t), fixture.Root(t)
	fixture.Write(t, source, "result.txt", "answer")
	fixture.Write(t, source, "unselected", "private")
	provenance := filereceipt.Provenance{RootID: "root", TaskID: "task", OriginRootID: "origin", InputSHA256: strings.Repeat("a", 64)}
	receipt, err := Capture(context.Background(), source, destination, []string{"result.txt", "missing"}, provenance)
	if err != nil {
		t.Fatal(err)
	}
	if len(receipt.Files) != 2 || receipt.Files[0].Status != "captured" || receipt.Files[1].Status != "absent" || receipt.Provenance != provenance || receipt.CapturedAt == "" {
		t.Fatalf("receipt=%+v", receipt)
	}
	if _, err = destination.Lstat("unselected"); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("undeclared file transferred")
	}
	bytes, err := destination.ReadFile("result.txt")
	if err != nil || string(bytes) != "answer" {
		t.Fatalf("bytes=%q err=%v", bytes, err)
	}
}

func TestCaptureSeparatesInvalidSourcesFromIOFailures(t *testing.T) {
	for _, test := range []struct {
		name, status, reason string
		setup                func(*testing.T, *os.Root, *os.Root)
	}{
		{"directory", "rejected", "not_regular", func(t *testing.T, source, _ *os.Root) {
			if err := source.Mkdir("selected", 0o700); err != nil {
				t.Fatal(err)
			}
		}},
		{"hardlink", "rejected", "hard_link", func(t *testing.T, source, _ *os.Root) {
			fixture.Write(t, source, "original", "x")
			if err := source.Link("original", "selected"); err != nil {
				t.Fatal(err)
			}
		}},
		{"oversize", "rejected", "too_large", func(t *testing.T, source, _ *os.Root) {
			f, err := source.OpenFile("selected", os.O_CREATE|os.O_WRONLY, 0o600)
			if err != nil {
				t.Fatal(err)
			}
			err = errors.Join(f.Truncate(manifest.MaxFileBytes+1), f.Close())
			if err != nil {
				t.Fatal(err)
			}
		}},
		{"source_io", "incomplete", "io_error", func(t *testing.T, source, _ *os.Root) {
			if err := source.Close(); err != nil {
				t.Fatal(err)
			}
		}},
		{"destination_io", "incomplete", "io_error", func(t *testing.T, source, destination *os.Root) {
			fixture.Write(t, source, "selected", "x")
			if err := destination.Close(); err != nil {
				t.Fatal(err)
			}
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			source, destination := fixture.Root(t), fixture.Root(t)
			test.setup(t, source, destination)
			receipt, err := Capture(t.Context(), source, destination, []string{"selected"}, filereceipt.Provenance{})
			if err != nil {
				t.Fatal(err)
			}
			file := receipt.Files[0]
			if file.Status != test.status || file.Reason != test.reason || file.Entry != nil {
				t.Fatalf("disposition=%+v", file)
			}
		})
	}
}

func TestCaptureEnforcesRemainingAggregateBudgetAndContinues(t *testing.T) {
	source, destination := fixture.Root(t), fixture.Root(t)
	fixture.Write(t, source, "first", "ab")
	fixture.Write(t, source, "too-big", "cd")
	fixture.Write(t, source, "last", "e")
	receipt, err := CaptureWithLimit(t.Context(), source, destination, []string{"first", "too-big", "last"}, filereceipt.Provenance{}, 3)
	if err != nil {
		t.Fatal(err)
	}
	if receipt.Files[0].Status != "captured" || receipt.Files[1].Status != "over_budget" || receipt.Files[1].Reason != "aggregate_byte_limit" || receipt.Files[2].Status != "captured" {
		t.Fatalf("receipt=%+v", receipt)
	}
	if _, err := destination.Lstat("too-big"); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("over-budget file published: %v", err)
	}
}

func TestCaptureDeadlineIsIncomplete(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	receipt, err := Capture(ctx, fixture.Root(t), fixture.Root(t), []string{"selected"}, filereceipt.Provenance{})
	if err != nil || receipt.Files[0].Status != "incomplete" || receipt.Files[0].Reason != "capture_deadline" {
		t.Fatalf("receipt=%+v err=%v", receipt, err)
	}
}
